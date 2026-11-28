// Package codexreplay defines the pinned sandbox wrapper protocol.
package codexreplay

import (
	"encoding/json"
	"errors"
	"math"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/hyscale-lab/aries/pkg/replay"
)

const (
	Node        = "/opt/aries/codex-replay/node"
	Codex       = "/opt/aries/codex-replay/codex"
	Runner      = "/opt/aries/codex-replay/runner.cjs"
	Supervisor  = "/opt/aries/codex-replay/supervisor.cjs"
	SocketDir   = "/tmp/aries-codex-replay"
	Socket      = SocketDir + "/trial.sock"
	NodeVersion = "v24.22.3"

	MaxRequestBytes = 1 << 20
	MaxTimeoutMS    = int64(math.MaxInt32)
	MaxSafeInteger  = 1<<53 - 1
)

// Input validates resolved settings and bounds the encoded runner request.
func Input(wrapper *replay.Wrapper, timeoutMS int64, foreground bool) ([]byte, error) {
	if wrapper == nil || strings.TrimSpace(wrapper.Script) == "" ||
		!utf8.ValidString(wrapper.Script) || strings.ContainsRune(wrapper.Script, 0) ||
		!path.IsAbs(wrapper.Workdir) || !utf8.ValidString(wrapper.Workdir) || strings.ContainsRune(wrapper.Workdir, 0) ||
		timeoutMS <= 0 || timeoutMS > MaxTimeoutMS {
		return nil, errors.New("Harbor wrapper request is invalid")
	}
	clean := path.Clean(wrapper.Workdir)
	if wrapper.Workdir != clean && (clean == "/" || wrapper.Workdir != clean+"/") {
		return nil, errors.New("Harbor wrapper workdir is not normalized")
	}
	if foreground && (wrapper.Login || strings.HasSuffix(wrapper.Workdir, "/")) {
		return nil, errors.New("Harbor foreground wrapper login or workdir is invalid")
	}
	data, err := json.Marshal(struct {
		*replay.Wrapper
		NodeVersion string `json:"node_version"`
		TimeoutMS   int64  `json:"timeout_ms"`
		MaxOutput   int    `json:"max_output_bytes"`
		Foreground  bool   `json:"foreground,omitempty"`
	}{wrapper, NodeVersion, timeoutMS, MaxRequestBytes, foreground})
	if err != nil || len(data) > MaxRequestBytes {
		return nil, errors.New("Harbor wrapper request exceeds the encoded bound")
	}
	return data, nil
}
