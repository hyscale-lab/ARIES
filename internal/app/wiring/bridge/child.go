package bridge

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	managed "github.com/hyscale-lab/aries/pkg/bridge"
	grpcbridge "github.com/hyscale-lab/aries/pkg/bridge/grpc"
	sshbridge "github.com/hyscale-lab/aries/pkg/bridge/ssh"
	"github.com/hyscale-lab/aries/pkg/bridge/ssh/codex"
	"github.com/hyscale-lab/aries/pkg/bridge/ssh/dsh"
	"github.com/hyscale-lab/aries/pkg/bridge/ssh/hermes"
	"github.com/hyscale-lab/aries/pkg/bridge/ssh/openclaw"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment/apptainer"
	"github.com/hyscale-lab/aries/pkg/deployment/docker"
	"github.com/hyscale-lab/aries/pkg/deployment/kubernetes"
	"github.com/sirupsen/logrus"
	"golang.org/x/crypto/ssh"
)

// ServeChild selects execution and native adapters; deployment resolves addresses
// for consumers outside the child. The child only reports each bound port.
func ServeChild(ctx context.Context, c managed.LaunchConfig, logger *logrus.Logger) error {
	var backend target.Backend
	var closeBackend func() error
	switch c.Backend {
	case "docker":
		d, err := docker.New(docker.Options{Socket: c.BackendEndpoint, Logger: logger})
		if err != nil {
			return err
		}
		backend = d
		closeBackend = d.Close
	case "kubernetes":
		// The endpoint is the sandbox namespace; the pod's service account
		// authorizes kubectl.
		k, err := kubernetes.New(kubernetes.Options{Namespace: c.BackendEndpoint, Logger: logger})
		if err != nil {
			return err
		}
		backend = k
		closeBackend = k.Close
	case "apptainer":
		// The endpoint is the state directory holding the sandboxes' records.
		a, err := apptainer.New(apptainer.Options{StateDir: c.BackendEndpoint, Logger: logger})
		if err != nil {
			return err
		}
		backend = a
		closeBackend = a.Close
	default:
		return errors.New("unsupported bridge execution backend")
	}
	defer closeBackend()
	native, err := newNative(c, logger)
	if err != nil {
		return err
	}
	return managed.Serve(ctx, managed.ServeOptions{Config: c, Backend: backend, NewNative: native, TaskUserReads: c.BridgeType == "codex-grpc"})
}

// newNative makes one host key per child process: every SSH listener of the
// run presents it.
func newNative(c managed.LaunchConfig, logger *logrus.Logger) (func(string, string) (managed.NativeServer, error), error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, err
	}
	return func(sandboxID, outputDir string) (managed.NativeServer, error) {
		options := sshbridge.Options{HostSigner: signer, SandboxID: sandboxID, ResolveListen: func(context.Context) (core.BridgeListen, error) { return c.Listen, nil }, OutputDir: outputDir, Logger: logger, OmitRawLog: !c.RetainRawLog}
		switch c.BridgeType {
		case "hermes-ssh":
			options.Dialect = hermes.Dialect{}
			return sshbridge.New(options)
		case "openclaw-ssh":
			return openclaw.New(options)
		case "codex-ssh":
			options.Dialect = codex.NewDialect(sandboxID)
			return sshbridge.New(options)
		case "dsh-ssh":
			options.Dialect = dsh.Dialect{}
			manager, err := sshbridge.New(options)
			if err != nil {
				return nil, err
			}
			return &dsh.Manager{Manager: manager}, nil
		case "hermes-grpc", "codex-grpc":
			return grpcbridge.New(grpcbridge.Options{SandboxID: sandboxID, ResolveListen: options.ResolveListen, OutputDir: outputDir, Logger: logger, OmitRawLog: options.OmitRawLog, DigestOnlyWrites: c.BridgeType == "codex-grpc"})
		default:
			return nil, errors.New("unsupported bridge protocol")
		}
	}, nil
}

var _ managed.NativeServer = (*sshbridge.Manager)(nil)

var _ managed.NativeServer = (*openclaw.Server)(nil)

var _ managed.NativeServer = (*grpcbridge.Manager)(nil)

var _ target.Backend = (*docker.Manager)(nil)

var _ target.Backend = (*kubernetes.Manager)(nil)

var _ target.Backend = (*apptainer.Manager)(nil)
