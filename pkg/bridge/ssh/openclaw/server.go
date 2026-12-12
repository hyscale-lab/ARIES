package openclaw

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/hyscale-lab/aries/pkg/bridge/ssh"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/sirupsen/logrus"
)

// prepareWorkspaceScript creates the alias required by the native SSH
// backend, and the directory that holds OpenClaw's copy of the skills with
// the link that makes the location OpenClaw lists reach it. Existing task
// files and symlinks are never replaced or reused: a task that owns
// .openclaw keeps it, and so does a task image that owns the copy's own
// directory, whose parent is the runtime root the walk above has just
// verified; the copy then has no place, which the second output line reports
// as an empty path. The alias stays with the independently owned sandbox,
// including after bridge revocation. The link does not: Stop removes it, so
// the candidate is evaluated with the working directory the task image left.
const prepareWorkspaceScript = `set -eu
canonical=$(cd "$1" && pwd -P)
alias="$2"
skills="$3"
if [ -e "$alias" ] || [ -L "$alias" ]; then
  echo "OpenClaw workspace path already exists: $alias" >&2
  exit 1
fi
parent=${alias%/*}
relative=${parent#/}
current=
while [ -n "$relative" ]; do
  part=${relative%%/*}
  if [ "$part" = "$relative" ]; then relative=; else relative=${relative#*/}; fi
  current="$current/$part"
  if [ -L "$current" ]; then
    echo "OpenClaw workspace ancestor is a symlink: $current" >&2
    exit 1
  fi
  if [ -e "$current" ]; then
    [ -d "$current" ] || { echo "OpenClaw workspace ancestor is not a directory: $current" >&2; exit 1; }
  else
    mkdir -m 755 -- "$current"
  fi
done
ln -s -- "$canonical" "$alias"
printf '%s\n' "$canonical"
link="${canonical%/}/.openclaw"
if [ -e "$link" ] || [ -L "$link" ]; then
  printf '\n'
  exit 0
fi
if mkdir -m 755 -- "$skills" 2>/dev/null && mkdir -m 755 -- "$skills/sandbox-skills" 2>/dev/null && ln -s -- "$skills" "$link" 2>/dev/null; then
  printf '%s\n' "$skills"
else
  printf '\n'
fi`

// removeSkillsLinkScript removes the bridge's own entry from the task's
// working directory and nothing else: a candidate that replaced the link with
// an entry of its own, or with a link of its own somewhere else, keeps it,
// since that work is the candidate's and belongs to whatever a benchmark
// captures. The script succeeds in both cases.
const removeSkillsLinkScript = `if [ -L "$1" ] && [ "$(readlink -- "$1")" = "$2" ]; then rm -f -- "$1"; fi`

// Server prepares OpenClaw's filesystem namespace before exposing SSH access.
// It borrows execution and leaves filesystem cleanup to sandbox removal,
// except for the one entry it adds to the task's own working directory.
type Server struct {
	manager    *ssh.Manager
	dialect    *Dialect
	logger     *logrus.Logger
	sandbox    target.Executor
	skillsLink string
	skillsCopy string
	mu         sync.Mutex
	used       bool
}

func New(options ssh.Options) (*Server, error) {
	dialect := &Dialect{}
	options.Dialect = dialect
	manager, err := ssh.New(options)
	if err != nil {
		return nil, err
	}
	return &Server{manager: manager, dialect: dialect, logger: options.Logger}, nil
}

func (server *Server) StartTarget(ctx context.Context, sandbox target.Executor) (core.ToolEndpoint, error) {
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.used {
		return core.ToolEndpoint{}, errors.New("OpenClaw bridge is already used or revoked")
	}
	server.used = true
	if sandbox == nil {
		return core.ToolEndpoint{}, errors.New("OpenClaw bridge target is required")
	}
	var stdout, stderr bytes.Buffer
	result, err := sandbox.ExecStream(ctx, core.Command{
		Path: remoteShell, Args: []string{"-c", prepareWorkspaceScript, "aries-openclaw-workspace", sandbox.Workdir(), virtualWorkspace, skillsHomeDirectory},
		Dir: "/", User: rootUser,
	}, nil, &stdout, &stderr)
	if err != nil {
		return core.ToolEndpoint{}, fmt.Errorf("prepare OpenClaw workspace alias: %w", err)
	}
	if result.ExitCode != 0 {
		return core.ToolEndpoint{}, fmt.Errorf("prepare OpenClaw workspace alias: exit %d: %s", result.ExitCode, strings.TrimSpace(stderr.String()))
	}
	reported := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(reported) != 2 || !strings.HasPrefix(reported[0], "/") {
		return core.ToolEndpoint{}, errors.New("OpenClaw workspace setup returned no absolute directory")
	}
	server.dialect.validationRoot = reported[0]
	switch {
	case strings.HasPrefix(reported[1], "/"):
		server.dialect.skillsHome = reported[1]
		server.sandbox = sandbox
		server.skillsLink = strings.TrimSuffix(reported[0], "/") + "/.openclaw"
		server.skillsCopy = reported[1]
	case reported[1] == "":
		if server.logger != nil {
			server.logger.Warnf("OpenClaw skills copy has no place under %s: .openclaw exists or could not be linked; the agent sees each skill's name and description only", reported[0])
		}
	default:
		return core.ToolEndpoint{}, fmt.Errorf("OpenClaw workspace setup reported an unexpected skills directory: %q", reported[1])
	}
	return server.manager.StartTarget(ctx, sandbox)
}

func (server *Server) Stop(ctx context.Context) error {
	server.mu.Lock()
	defer server.mu.Unlock()
	server.used = true
	cleanup := server.unlinkSkillsCopy(ctx)
	return errors.Join(cleanup, server.manager.Stop(ctx))
}

// CleanSandbox takes the bridge's own entry out of the task's working
// directory while borrowed admission is still open. The managed release calls
// it before it revokes, because a command sent afterwards is refused; Stop
// calls it too, for a caller that drives this bridge directly, and once the
// entry is gone the second call does nothing.
func (server *Server) CleanSandbox(ctx context.Context) error {
	server.mu.Lock()
	defer server.mu.Unlock()
	return server.unlinkSkillsCopy(ctx)
}

// unlinkSkillsCopy takes the bridge's own entry out of the task's working
// directory. A benchmark that captures the candidate's tree captures whatever
// is in it: SWE-bench Pro stages the working directory itself, so a link left
// behind would be recorded and applied as part of the candidate's repair. Only
// the link this bridge made is removed, and the bridge forgets it only once it
// is gone, so a caller that can try again has something to try. The failure is
// returned, since a tree that still holds a bridge entry must not be presented
// as the task's own; the copy outside the task's files goes with the sandbox
// either way.
func (server *Server) unlinkSkillsCopy(ctx context.Context) error {
	if server.sandbox == nil || server.skillsLink == "" {
		return nil
	}
	link := server.skillsLink
	var stdout, stderr bytes.Buffer
	result, err := server.sandbox.ExecStream(ctx, core.Command{
		Path: remoteShell, Args: []string{"-c", removeSkillsLinkScript, "aries-openclaw-skills-unlink", link, server.skillsCopy},
		Dir: "/", User: rootUser,
	}, nil, &stdout, &stderr)
	switch {
	case err != nil:
		return fmt.Errorf("remove OpenClaw skills link %s: %w", link, err)
	case result.ExitCode != 0:
		return fmt.Errorf("remove OpenClaw skills link %s: exit %d: %s", link, result.ExitCode, strings.TrimSpace(stderr.String()))
	}
	server.skillsLink = ""
	return nil
}
