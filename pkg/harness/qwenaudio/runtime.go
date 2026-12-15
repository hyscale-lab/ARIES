package qwenaudio

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// GatewayPort is where the Gateway listens inside the harness runtime.
const GatewayPort = 3101

// Frontend selects the realtime model behind the Gateway.
type Frontend struct {
	Provider string // openai or dashscope
	Model    string
	URL      string
	Voice    string
}

// Launch is everything the launcher needs besides secrets, which it reads
// from staged files so they never appear in rendered text.
type Launch struct {
	Frontend Frontend
	// Backend is the Gateway's AGENT_PROTOCOL for the harness's agent
	// ("hermes", "openclaw", "codex"), or "none" when the frontend calls the
	// task's tools itself.
	Backend string
	// BackendEnv is the harness's own settings for starting its agent, such
	// as the binary and the task workdir; single-line NAME=value entries.
	BackendEnv []string
	// PermissionMode is the Gateway's backend permission mode: "full" where
	// ARIES already grants the agent everything in its sandbox, "native"
	// where the backend's own approval policy applies (OpenClaw refuses full).
	PermissionMode string
	// DataDir is the Gateway's configuration root (QWAUDIO_CONFIG_DIR): its
	// config, data, state and cache live under it, outside the task workdir.
	DataDir string
	// FrontendKeyPath and AccessTokenPath are staged secret files.
	FrontendKeyPath string
	AccessTokenPath string
	// Home is the HOME of the Gateway process, outside the workdir.
	Home string
	// AssistantPath, when set, is the persona file replacing the default.
	AssistantPath string
	// Forwards relay the task's MCP servers to the frontend (frontend-direct).
	Forwards      []Forward
	ForwarderPath string
	MCPScriptPath string
	MCPConfigPath string
}

// singleLine reports that each value has no NUL or line break. Values may
// hold quotes: every shell rendering goes through ShellQuote.
func singleLine(values ...string) bool {
	for _, value := range values {
		if strings.ContainsAny(value, "\x00\r\n") {
			return false
		}
	}
	return true
}

// Environment returns the Gateway's non-secret settings. The frontend may
// only talk and delegate: web search, knowledge and memory are off so it
// cannot answer a task without the backend.
func (l Launch) Environment() ([]string, error) {
	if l.Frontend.Provider != "openai" && l.Frontend.Provider != "dashscope" {
		return nil, fmt.Errorf("qwen-audio frontend provider %q is unsupported", l.Frontend.Provider)
	}
	switch l.Backend {
	case "hermes", "openclaw", "codex", "deepseek", "none":
	default:
		return nil, fmt.Errorf("qwen-audio backend %q is unsupported", l.Backend)
	}
	if l.Backend != "none" && l.PermissionMode != "full" && l.PermissionMode != "native" {
		return nil, fmt.Errorf("qwen-audio backend permission mode %q is unsupported", l.PermissionMode)
	}
	for _, entry := range l.BackendEnv {
		if name, _, ok := strings.Cut(entry, "="); !ok || name == "" || !singleLine(entry) {
			return nil, fmt.Errorf("qwen-audio backend setting %q is invalid", entry)
		}
	}
	if !singleLine(l.Frontend.Model, l.Frontend.URL, l.Frontend.Voice, l.DataDir, l.AssistantPath, l.Home) {
		return nil, errors.New("qwen-audio settings must be single-line values")
	}
	if !strings.HasPrefix(l.DataDir, "/") || !strings.HasPrefix(l.Home, "/") {
		return nil, errors.New("qwen-audio data and home directories must be absolute")
	}
	environment := []string{
		"HOST=0.0.0.0",
		"PORT=" + strconv.Itoa(GatewayPort),
		"QWEN_AUDIO_REALTIME_PROVIDER=" + l.Frontend.Provider,
		"AGENT_PROTOCOL=" + l.Backend,
		"QWAUDIO_CONFIG_DIR=" + l.DataDir,
		"HOME=" + l.Home,
		// Frontend extras that could act or answer without the backend, or
		// carry state between tasks, are off; each name was checked against
		// the pinned release.
		"QWEN_AUDIO_WEB_SEARCH_PROVIDER=none",
		"QWEN_AUDIO_WEB_TOOLS_ENABLED=false",
		"QWEN_AUDIO_KNOWLEDGE_TOOL_ENABLED=false",
		"QWEN_AUDIO_SCHEDULE_TOOL_ENABLED=false",
		"QWEN_AUDIO_AGENT_REMINDER_SCHEDULER=false",
		"QWEN_AUDIO_NOTES_TOOL_ENABLED=false",
		"QWEN_AUDIO_RECALL_TOOL_ENABLED=false",
		"QWEN_AUDIO_MEMORY_AUTO=off",
		// Computer use would hand the backend a desktop-control MCP server.
		"QWEN_AUDIO_AGENT_COMPUTER_USE=false",
	}
	if l.Frontend.Model != "" {
		environment = append(environment, "QWEN_AUDIO_REALTIME_MODEL="+l.Frontend.Model)
	}
	if l.Frontend.URL != "" {
		environment = append(environment, "QWEN_AUDIO_REALTIME_URL="+l.Frontend.URL)
	}
	if l.Frontend.Voice != "" {
		environment = append(environment, "QWEN_AUDIO_REALTIME_VOICE="+l.Frontend.Voice)
	}
	if l.AssistantPath != "" {
		environment = append(environment, "QWEN_AUDIO_AGENT_ASSISTANT_PROFILE_PATH="+l.AssistantPath)
	}
	if l.Backend != "none" {
		environment = append(environment, "QWEN_AUDIO_AGENT_BACKEND_PERMISSION_MODE="+l.PermissionMode)
		environment = append(environment, l.BackendEnv...)
	}
	if len(l.Forwards) != 0 {
		environment = append(environment, "QWEN_AUDIO_FRONTEND_MCP_CONFIG="+l.MCPConfigPath)
	}
	return environment, nil
}

// LauncherTail is the end of the runtime's launch script: it exports the
// staged secrets, starts the MCP relays and discovery for frontend-direct,
// then replaces itself with the Gateway. Every argument is single-quoted, so
// a route such as /tools(v1)/mcp reaches the scripts unchanged.
func (l Launch) LauncherTail() ([]byte, error) {
	if !singleLine(l.FrontendKeyPath, l.AccessTokenPath, l.ForwarderPath, l.MCPScriptPath, l.MCPConfigPath) {
		return nil, errors.New("qwen-audio launcher paths must be single-line values")
	}
	script := `QWEN_AUDIO_REALTIME_API_KEY="$(cat ` + ShellQuote(l.FrontendKeyPath) + `)"
export QWEN_AUDIO_REALTIME_API_KEY
QWEN_AUDIO_GATEWAY_ACCESS_TOKEN="$(cat ` + ShellQuote(l.AccessTokenPath) + `)"
export QWEN_AUDIO_GATEWAY_ACCESS_TOKEN
`
	if len(l.Forwards) != 0 {
		for _, forward := range l.Forwards {
			if forward.TimeoutMs < minFrontendToolTimeoutMs || forward.TimeoutMs > MaxFrontendToolTimeoutMs {
				return nil, fmt.Errorf("qwen-audio tool timeout for %s must be %d-%d ms", forward.Name, minFrontendToolTimeoutMs, MaxFrontendToolTimeoutMs)
			}
			if strings.ContainsAny(forward.Path, "\x00\r\n\t ") {
				return nil, fmt.Errorf("qwen-audio MCP route for %s must not contain whitespace", forward.Name)
			}
		}
		script += shellCommand("node", append([]string{l.ForwarderPath}, ForwarderArgs(l.Forwards)...)...) + ` &
` + shellCommand("node", append([]string{l.MCPScriptPath, l.MCPConfigPath}, FrontendMCPArgs(l.Forwards)...)...) + `
`
	}
	script += `exec qwenaudio gateway --lan
`
	return []byte(script), nil
}

// ShellQuote quotes value as one POSIX shell word.
func ShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// shellCommand renders name with each argument quoted as one shell word.
func shellCommand(name string, args ...string) string {
	quoted := make([]string, 0, len(args)+1)
	quoted = append(quoted, name)
	for _, arg := range args {
		quoted = append(quoted, ShellQuote(arg))
	}
	return strings.Join(quoted, " ")
}
