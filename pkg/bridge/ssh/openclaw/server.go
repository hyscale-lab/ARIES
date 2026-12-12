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
// files and symlinks are never replaced: a task that owns .openclaw keeps
// it, and the copy then has no place, which the second output line reports
// as an empty path. Both stay with the independently owned sandbox,
// including after bridge revocation.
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
if mkdir -p -m 755 -- "$skills" 2>/dev/null && mkdir -p -m 755 -- "$skills/sandbox-skills" 2>/dev/null && ln -s -- "$skills" "$link" 2>/dev/null; then
  printf '%s\n' "$skills"
else
  printf '\n'
fi`

// Server prepares OpenClaw's filesystem namespace before exposing SSH access.
// It borrows execution and leaves filesystem cleanup to sandbox removal.
type Server struct {
	manager *ssh.Manager
	dialect *Dialect
	logger  *logrus.Logger
	mu      sync.Mutex
	used    bool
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
	return server.manager.Stop(ctx)
}
