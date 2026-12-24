// Package grpc serves the aries.sandbox.v1 contract, granting one harness
// narrow, audited, revocable access to one task sandbox through a borrowed
// target. The server is plaintext and authenticates no caller.
package grpc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

const (
	defaultBridgeCleanup = 20 * time.Second

	// lockedUsername is the endpoint user the run service requires, as on SSH.
	lockedUsername = "aries"

	// Bound each output source independently. Start can carry 16 MiB of stdin.
	defaultOutputLimit = 16 << 20
	maxMessageBytes    = 64 << 20

	// refusedExitCode marks a record for a call that never ran, as Hermes's SSH
	// dialect does.
	refusedExitCode = -1
	kindExec        = "exec"

	// toolCallIDKey is the metadata key that names the harness tool call a
	// sandbox call serves. The value is wire-supplied, so the bridge records
	// only one value of at most maxToolCallIDBytes from toolCallIDChars.
	toolCallIDKey      = "aries-tool-call-id"
	maxToolCallIDBytes = 128
	toolCallIDChars    = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._:-"
	// invalidToolCallID is the refusal message for an id outside the bound.
	invalidToolCallID = "malformed tool call id"
	// auditFailed is the refusal message after the audit latched an error.
	auditFailed = "bridge audit failed"
)

// Options are the host-local inputs to one gRPC bridge.
type Options struct {
	SandboxID string
	// ResolveListen supplies the local binding. Deployment resolves reachable endpoints.
	ResolveListen  func(context.Context) (core.BridgeListen, error)
	OutputDir      string
	CleanupTimeout time.Duration
	Logger         *logrus.Logger
	// OmitRawLog drops grpc_raw.log, the only artifact holding binary stdin
	// and written content that the structured log omits.
	OmitRawLog bool
}

// Manager owns one occurrence and serves its calls to the borrowed target.
type Manager struct {
	used           bool
	sandboxID      string
	resolveListen  func(context.Context) (core.BridgeListen, error)
	outputDir      string
	cleanupTimeout time.Duration
	logger         *logrus.Logger
	omitRawLog     bool

	mu       sync.Mutex
	active   *bridgeSession
	stopping bool
	stopDone chan struct{}
	stopErr  error
}

type bridgeSession struct {
	sandbox      target.Executor
	sandboxID    string
	listener     net.Listener
	server       *grpc.Server
	serveCtx     context.Context
	cancel       context.CancelFunc
	artifactDir  string
	toolLogPath  string
	rawLogPath   string
	audit        *bridgekit.AuditWriter
	e2b          *e2bService
	partialStart bool

	// revoked is set before the transport is touched, so a call arriving
	// concurrently is refused by construction rather than by timing.
	revoked    atomic.Bool
	revokeOnce sync.Once
	wait       sync.WaitGroup
	mu         sync.Mutex
	done       chan struct{}
}

func New(options Options) (*Manager, error) {
	if options.SandboxID == "" {
		return nil, errors.New("gRPC sandbox ID is required")
	}
	if options.ResolveListen == nil {
		return nil, errors.New("gRPC bridge listen resolver is required")
	}
	if strings.TrimSpace(options.OutputDir) == "" {
		return nil, errors.New("gRPC output directory is required")
	}
	outputDir, err := filepath.Abs(options.OutputDir)
	if err != nil {
		return nil, fmt.Errorf("resolve gRPC output directory: %w", err)
	}
	if err := bridgekit.EnsurePrivateDirectory(outputDir); err != nil {
		return nil, fmt.Errorf("prepare gRPC output directory: %w", err)
	}
	if options.CleanupTimeout <= 0 {
		options.CleanupTimeout = defaultBridgeCleanup
	}
	if options.Logger == nil {
		options.Logger = logrus.StandardLogger()
	}
	return &Manager{
		sandboxID: options.SandboxID, resolveListen: options.ResolveListen,
		outputDir: outputDir, cleanupTimeout: options.CleanupTimeout,
		logger: options.Logger, omitRawLog: options.OmitRawLog,
	}, nil
}

// StartTarget serves a borrowed execution capability without sandbox lifecycle authority.
func (manager *Manager) StartTarget(ctx context.Context, sandbox target.Executor) (core.ToolEndpoint, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.used || manager.active != nil || manager.stopping {
		return core.ToolEndpoint{}, errors.New("gRPC bridge is already active")
	}
	if sandbox == nil {
		return core.ToolEndpoint{}, errors.New("gRPC target is required")
	}
	listen, err := manager.resolveListen(ctx)
	if err != nil {
		return core.ToolEndpoint{}, fmt.Errorf("resolve bridge listener: %w", err)
	}
	bindIP := net.ParseIP(listen.BindHost)
	if bindIP == nil || listen.BindPort < 0 || listen.BindPort > 65535 {
		return core.ToolEndpoint{}, errors.New("gRPC bridge requires a bind IP and valid port")
	}
	manager.used = true
	session := &bridgeSession{sandbox: sandbox, sandboxID: manager.sandboxID, artifactDir: manager.outputDir}
	fail := func(primary error) (core.ToolEndpoint, error) {
		session.partialStart = true
		session.revoke()
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), manager.cleanupTimeout)
		defer cancel()
		cleanupErr := session.finalize(cleanupCtx)
		if cleanupErr != nil {
			manager.active = session
		}
		return core.ToolEndpoint{}, errors.Join(primary, cleanupErr)
	}
	if err := bridgekit.EnsurePrivateDirectory(session.artifactDir); err != nil {
		return fail(fmt.Errorf("create private gRPC artifact directory: %w", err))
	}
	session.toolLogPath = filepath.Join(session.artifactDir, "tool-calls.jsonl")
	if !manager.omitRawLog {
		session.rawLogPath = filepath.Join(session.artifactDir, "grpc_raw.log")
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(listen.BindHost, strconv.Itoa(listen.BindPort)))
	if err != nil {
		return fail(fmt.Errorf("listen on configured bridge host: %w", err))
	}
	session.listener = listener
	structured, err := bridgekit.OpenAuditFile(session.toolLogPath)
	if err != nil {
		return fail(fmt.Errorf("create gRPC tool log: %w", err))
	}
	var raw *bridgekit.AuditFile
	if session.rawLogPath != "" {
		raw, err = bridgekit.OpenAuditFile(session.rawLogPath)
		if err != nil {
			return fail(errors.Join(fmt.Errorf("create gRPC raw log: %w", err), structured.Close()))
		}
	}
	session.audit = bridgekit.NewAuditWriter(structured, raw)
	grant, _ := sandbox.(*target.Borrowed)
	var user target.GuestIdentity
	if grant != nil {
		lookup, cancel := context.WithTimeout(ctx, manager.cleanupTimeout)
		user = grant.GuestIdentity(lookup)
		cancel()
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
	}
	session.serveCtx, session.cancel = context.WithCancel(context.Background())
	session.server = grpc.NewServer(
		grpc.MaxRecvMsgSize(maxMessageBytes), grpc.MaxSendMsgSize(maxMessageBytes),
		// Stop must not return while a handler can still write its record;
		// see revoke.
		grpc.WaitForHandlers(true))
	sandboxv1.RegisterSandboxServer(session.server, &service{session: session})
	if grant != nil {
		session.registerE2B(grant, user)
	}
	session.wait.Add(1)
	go func() {
		defer session.wait.Done()
		_ = session.server.Serve(listener)
	}()
	manager.active = session
	manager.stopErr = nil
	address := listener.Addr().String()
	manager.logger.WithContext(ctx).WithFields(logrus.Fields{"address": address, "container": sandbox.ContainerName()}).Info("gRPC bridge started")
	return core.ToolEndpoint{Protocol: "grpc", Address: address, Username: lockedUsername, Workdir: sandbox.Workdir(), LogPaths: session.logPaths()}, nil
}

// logPaths omits grpc_raw.log when it was not retained, so the endpoint never
// advertises an artifact that does not exist.
func (session *bridgeSession) logPaths() []string {
	if session.rawLogPath == "" {
		return []string{session.toolLogPath}
	}
	return []string{session.toolLogPath, session.rawLogPath}
}

func (manager *Manager) Stop(ctx context.Context) error {
	manager.mu.Lock()
	if manager.active == nil && !manager.stopping {
		manager.used = true
		err := manager.stopErr
		manager.mu.Unlock()
		return err
	}
	if manager.stopping {
		done := manager.stopDone
		manager.mu.Unlock()
		select {
		case <-done:
			manager.mu.Lock()
			err := manager.stopErr
			manager.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	session := manager.active
	manager.stopping = true
	manager.stopDone = make(chan struct{})
	done := manager.stopDone
	manager.mu.Unlock()

	session.revoke()
	err := session.finalize(ctx)
	manager.mu.Lock()
	manager.stopErr = err
	manager.stopping = false
	if err == nil {
		manager.active = nil
	}
	close(done)
	manager.mu.Unlock()
	return err
}

// revoke marks the session revoked, cancels running calls, and stops the
// server. All cleanup attempts share one waiter, including retries after a
// deadline.
func (session *bridgeSession) revoke() {
	session.revokeOnce.Do(func() {
		session.revoked.Store(true)
		if session.cancel != nil {
			session.cancel()
		}
		if session.server != nil {
			// Stop waits for every handler, so it runs counted in wait and
			// finalize seals the audit only after it returns.
			session.wait.Add(1)
			go func() {
				defer session.wait.Done()
				session.server.Stop()
				if session.e2b != nil {
					session.e2b.workers.Wait()
				}
			}()
		} else if session.listener != nil {
			_ = session.listener.Close()
		}
		done := make(chan struct{})
		session.mu.Lock()
		session.done = done
		session.mu.Unlock()
		go func() { session.wait.Wait(); close(done) }()
	})
}

// finalize joins every handler, then seals the audit. A timeout leaves the
// session pending, so a later Stop can retry.
func (session *bridgeSession) finalize(ctx context.Context) error {
	session.mu.Lock()
	done := session.done
	session.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		return ctx.Err()
	}
	auditErr := session.audit.SealAndWait(ctx)
	if !session.audit.Finished() {
		return auditErr
	}
	cleanupErr := auditErr
	if session.e2b != nil {
		cleanupErr = errors.Join(cleanupErr, session.e2b.cleanup(ctx))
	}
	if session.partialStart && cleanupErr == nil {
		cleanupErr = os.RemoveAll(session.artifactDir)
	}
	return cleanupErr
}

// callContext ends when the client goes away or the session is revoked.
func (session *bridgeSession) callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	callCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session.serveCtx, cancel)
	return callCtx, func() { stop(); cancel() }
}

// service implements the generated server. It holds the session rather than
// the manager so that a call can never observe a later session.
type service struct {
	sandboxv1.UnimplementedSandboxServer
	session *bridgeSession
}

// incomingToolCallID returns the tool call id the client sent, or "" when it
// sent none. A value outside the bound is not valid and returns "", so the
// refusal record does not hold it.
func incomingToolCallID(ctx context.Context) (string, bool) {
	values := metadata.ValueFromIncomingContext(ctx, toolCallIDKey)
	if len(values) == 0 {
		return "", true
	}
	// Trim leaves nothing only when every character is in the set.
	if len(values) > 1 || len(values[0]) > maxToolCallIDBytes || strings.Trim(values[0], toolCallIDChars) != "" {
		return "", false
	}
	return values[0], true
}

func (session *bridgeSession) writeRecord(record toolCallRecord, raw rawGRPCRecord) {
	record.SandboxID = session.sandboxID
	record.ContainerID = session.sandbox.ContainerID()
	record.ContainerName = session.sandbox.ContainerName()
	record.RunID = session.sandbox.RunID()
	record.TaskID = session.sandbox.TaskID()
	raw.Status = record.Status
	raw.SandboxID = session.sandboxID
	raw.RunID = record.RunID
	raw.TaskID = record.TaskID
	raw.ContainerID = record.ContainerID
	session.audit.Enqueue(&record, raw)
}
