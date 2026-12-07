package config

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/hyscale-lab/aries/pkg/containerimage"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/model"
)

const defaultOutputDir = "runs"

// Config is one explicit experiment profile. It has no inheritance, templates,
// merging, or secret values.
type Config struct {
	Name          string           `json:"name"`
	VersionsFile  string           `json:"versions_file"`
	OverridesFile string           `json:"overrides_file,omitempty"`
	Benchmark     BenchmarkConfig  `json:"benchmark"`
	Harness       HarnessConfig    `json:"harness"`
	Sandbox       SandboxConfig    `json:"sandbox"`
	Bridge        BridgeConfig     `json:"bridge"`
	Runtime       RuntimeConfig    `json:"runtime"`
	Model         ProfileModel     `json:"model"`
	Execution     ExecutionConfig  `json:"execution,omitempty"`
	OutputDir     string           `json:"output_dir"`
	Versions      Versions         `json:"-"`
	Overrides     RuntimeOverrides `json:"-"`
}

// ExecutionConfig controls bounded occurrence scheduling above the Runner.
type ExecutionConfig struct {
	Concurrency  int           `json:"concurrency"`
	LoopDuration string        `json:"loop_duration,omitempty"`
	Loop         time.Duration `json:"-"`
	// ArrivalsFile and ArrivalRatePerMin turn the run into an open loop: each
	// task starts at the offset the trace gives it, scaled from the trace's
	// base rate to ArrivalRatePerMin, instead of as soon as a worker is free.
	// Concurrency still caps the tasks in flight; set it at or above the task
	// count so the schedule, not the pool, decides when a task starts.
	ArrivalsFile      string  `json:"arrivals_file,omitempty"`
	ArrivalRatePerMin float64 `json:"arrival_rate_per_min,omitempty"`
}

// RuntimeConfig selects the model service. Mode is the ownership distinction:
// "external" is an endpoint ARIES validates but never starts, configures, or
// stops; "managed" is a host process ARIES owns for the run. Backend names the
// kind of service behind the endpoint, not a runtime ARIES prepares: it
// selects the preflight and the provider each harness renders. "deepseek" is
// the official DeepSeek endpoint with its own preflight; "openai" is any other
// OpenAI-compatible server (vLLM, llama.cpp, a gateway) with generic /v1/models
// discovery; both are external only. "sglang" shares that discovery, may be
// external or managed; only managed mode requires a native YAML launch file.
type RuntimeConfig struct {
	Backend string              `json:"backend"`
	Mode    string              `json:"mode"`
	Config  RuntimeConfigValues `json:"config,omitempty"`
}

type RuntimeConfigValues struct {
	File               string        `json:"file,omitempty"`
	Executable         string        `json:"executable,omitempty"`
	StartupTimeoutText string        `json:"startup_timeout,omitempty"`
	StopTimeoutText    string        `json:"stop_timeout,omitempty"`
	StartupTimeout     time.Duration `json:"-"`
	StopTimeout        time.Duration `json:"-"`
	ResolvedFile       string        `json:"-"`
	GPUIndices         []int         `json:"gpu_indices,omitempty"`
}

// RuntimeOverrides contains sparse, explicitly present runtime changes.
type RuntimeOverrides struct {
	HarnessResources      ResourceOverrides `json:"harness_resources,omitempty"`
	AgentSandboxResources ResourceOverrides `json:"agent_sandbox_resources,omitempty"`
	AgentTimeoutSeconds   *float64          `json:"agent_timeout_seconds,omitempty"`
	AgentTimeout          *time.Duration    `json:"-"`
	// VerifierTimeoutFloorSeconds raises a Terminal-Bench task's verifier
	// budget to at least this value. It never lowers a declared budget.
	VerifierTimeoutFloorSeconds *float64       `json:"verifier_timeout_floor_seconds,omitempty"`
	VerifierTimeoutFloor        *time.Duration `json:"-"`
}

// ResourceOverrides changes only the named container resource dimensions.
// Zero removes that dimension's limit.
type ResourceOverrides struct {
	CPU      *float64 `json:"cpu,omitempty"`
	MemoryMB *int     `json:"memory_mb,omitempty"`
}

type ProfileModel struct {
	ID              string `json:"id"`
	BaseURL         string `json:"base_url"`
	APIKeyEnv       string `json:"api_key_env"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// ContextLength, MaxTokens, and Temperature are optional. They reach the
	// consumer through core.ModelConfig. Support is validated per consumer.
	ContextLength int      `json:"context_length,omitempty"`
	MaxTokens     int      `json:"max_tokens,omitempty"`
	Temperature   *float64 `json:"temperature,omitempty"`
}

// validateGeneration checks common numeric bounds. Consumers separately reject
// settings that they cannot apply.
func (m ProfileModel) validateGeneration() error {
	return model.ValidateGeneration(m.coreModel(""))
}

type BenchmarkConfig struct {
	Type        string                `json:"type"`
	Root        string                `json:"root"`
	Tasks       []string              `json:"tasks"`
	Environment *BenchmarkEnvironment `json:"environment,omitempty"`
	Judge       *JudgeConfig          `json:"judge,omitempty"`
	Fact        *FactConfig           `json:"fact,omitempty"`
	Toolathlon  *ToolathlonConfig     `json:"toolathlon,omitempty"`
}

// ToolathlonConfig tunes the Toolathlon adapter (see BenchmarkConfig). All
// fields are optional; the adapter's defaults are Toolathlon's own.
type ToolathlonConfig struct {
	// GatewayPort is the in-sandbox port of Toolathlon's MCP gateway; the
	// harness's MCP client is pointed at it by the adapter.
	GatewayPort int `json:"gateway_port,omitempty"`
	// AppHost is where the self-hosted applications (Canvas, poste.io,
	// WooCommerce) listen as seen from the Docker host; empty means the
	// sandbox's default gateway.
	AppHost string `json:"app_host,omitempty"`
	// MaxSteps is Toolathlon's max_steps_under_single_turn_mode, recorded in
	// its task bundle.
	MaxSteps int `json:"max_steps,omitempty"`
	// CredentialsEnv maps fields of Toolathlon's configs/token_key_session.py
	// to the host environment variables holding their values, and
	// CredentialFilesEnv maps the key files that file names (paths under
	// configs/) to variables holding their contents. Like model.api_key_env
	// they name variables only, so the values never enter a profile or a
	// saved configuration. They make the tasks that need a third-party
	// account (GitHub, Google, Hugging Face, Notion, Snowflake, W&B, YouTube)
	// loadable; without them those tasks are refused at task load.
	CredentialsEnv     map[string]string `json:"credentials_env,omitempty"`
	CredentialFilesEnv map[string]string `json:"credential_files_env,omitempty"`
}

// BenchmarkCredentialEnv names the environment variables whose values the
// benchmark puts where the agent can read them, so the harness scrubs them
// from what it saves: Toolathlon's account credentials, which reach the
// sandbox with its MCP servers. The harness is never given the values.
func (c Config) BenchmarkCredentialEnv() []string {
	settings := c.Benchmark.Toolathlon
	if c.Benchmark.Type != "toolathlon" || settings == nil {
		return nil
	}
	var names []string
	for _, mapping := range []map[string]string{settings.CredentialsEnv, settings.CredentialFilesEnv} {
		for _, name := range mapping {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// BenchmarkEnvironment describes the task sandbox for benchmarks (currently
// only Deep Research Bench) that have no per-task environment source of
// their own, unlike Terminal-Bench 2's task.toml and SWE-bench Pro's dataset
// rows. AllowNetwork is
// deliberately not configurable here: Deep Research Bench forces it on
// unconditionally because its tasks are open-ended web research.
type BenchmarkEnvironment struct {
	Image     string            `json:"image"`
	Workdir   string            `json:"workdir,omitempty"`
	CPU       float64           `json:"cpu,omitempty"`
	MemoryMB  int               `json:"memory_mb,omitempty"`
	StorageMB int               `json:"storage_mb,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

// JudgeConfig identifies the LLM used to grade Deep Research Bench reports
// or SWE-Atlas QA answers using the same model settings as the harness.
//
// Enabled is a master switch for all LLM-based grading. For
// deepresearchbench, setting it to false also disables FACT (see
// BenchmarkConfig.Fact), even if a fact block is separately configured — a
// still-present fact block is silently skipped rather than rejected in that
// case (see deepresearchbench.New's FactSkipReason). For sweatlasqa, setting
// it to false skips rubric grading entirely (see sweatlas.New's
// JudgeDisabled). It is a pointer so "unset" (defaults to enabled, matching
// today's always-on grading behavior) is distinguishable from an explicit
// "false", mirroring HarnessSubagentsConfig.Enabled. The other fields must
// be left empty when Enabled is false, since they would otherwise be
// meaningless.
type JudgeConfig struct {
	ProfileModel
	Enabled  *bool  `json:"enabled,omitempty"`
	Provider string `json:"provider"`
}

func (j JudgeConfig) CoreModel() core.ModelConfig {
	return j.ProfileModel.coreModel(j.Provider)
}

func (j JudgeConfig) validate() error {
	if j.Enabled != nil && !*j.Enabled {
		if j.Provider != "" || j.ProfileModel != (ProfileModel{}) {
			return errors.New("judge model fields must not be set when judge.enabled is false")
		}
		return nil
	}
	if strings.TrimSpace(j.Provider) == "" {
		return errors.New("judge.provider is required")
	}
	if err := validateHTTPBaseURL("judge.base_url", j.BaseURL); err != nil {
		return err
	}
	if strings.TrimSpace(j.ID) == "" {
		return errors.New("judge.id is required")
	}
	if !validEnvName(j.APIKeyEnv) {
		return errors.New("judge.api_key_env must be an environment variable name")
	}
	if err := j.ProfileModel.validateGeneration(); err != nil {
		return fmt.Errorf("judge: %w", err)
	}
	if j.ContextLength != 0 {
		return errors.New("judge.context_length is unsupported by Chat Completions judges")
	}
	if _, err := model.ReasoningBody(j.CoreModel()); err != nil {
		return fmt.Errorf("judge: %w", err)
	}
	return nil
}

// FactConfig identifies the LLM used for the FACT citation-extraction/
// deduplication/validation pipeline, plus the Jina AI Reader API key used to
// scrape cited URLs (see BenchmarkConfig.Fact). The model fields
// (Provider/BaseURL/ID/APIKeyEnv) are optional as a group and default to the
// profile's main model identity when all left empty; JinaAPIKeyEnv is always
// required to enable FACT at all.
type FactConfig struct {
	Provider      string `json:"provider"`
	BaseURL       string `json:"base_url"`
	ID            string `json:"model"`
	APIKeyEnv     string `json:"api_key_env"`
	JinaAPIKeyEnv string `json:"jina_api_key_env"`
}

func (f FactConfig) CoreModel() core.ModelConfig {
	return core.ModelConfig{Provider: f.Provider, BaseURL: f.BaseURL, Model: f.ID, APIKeyEnv: f.APIKeyEnv}
}

type HarnessConfig struct {
	Deployment      DeploymentConfig             `json:"deployment,omitempty"`
	Type            string                       `json:"type"`
	Mode            string                       `json:"mode,omitempty"`
	Realtime        HarnessRealtimeConfig        `json:"realtime,omitempty"`
	VoiceTranscribe HarnessVoiceTranscribeConfig `json:"voice_transcribe,omitempty"`
	// VoiceFrontend configures harness.mode "voice-frontend": a realtime voice
	// frontend (qwen-audio-agent) in front of the agent, which it reaches over
	// ACP. Valid only in that mode, which requires Hermes.
	VoiceFrontend *HarnessVoiceFrontendConfig `json:"voice_frontend,omitempty"`
	WebSearch     HarnessWebSearchConfig      `json:"web_search,omitempty"`
	Subagents     HarnessSubagentsConfig      `json:"subagents,omitempty"`
	// MCPServers configures external or in-harness Model Context Protocol (MCP) servers
	// for Hermes and OpenClaw harnesses.
	MCPServers []core.MCPServerConfig `json:"mcp_servers,omitempty"`
	// Compaction is rendered only by Hermes today (see
	// (*HarnessConfig).validateHermesBlocks) but names a general harness
	// capability, so it lives on the shared struct and is gated by an
	// explicit type check, same as WebSearch above. An absent block keeps
	// Hermes's own defaults.
	Compaction *HarnessCompactionConfig `json:"compaction,omitempty"`
	// Hermes holds settings that exist only because of how Hermes is
	// configured and mean nothing to another harness. Such escape hatches go
	// under this type-specific block rather than onto the shared fields.
	Hermes *HarnessHermesConfig `json:"hermes,omitempty"`
	// Codex selects the installed, unmodified Codex CLI. It is valid only with
	// harness.type "codex", which requires it.
	Codex *HarnessCodexConfig `json:"codex,omitempty"`
	// Plugins selects portable plugin packages pinned in the version catalog's
	// plugins map. The same entries work with every harness that supports
	// them; each renders the packages' skills and MCP servers natively.
	Plugins []HarnessPluginConfig `json:"plugins,omitempty"`
}

// HarnessCodexConfig is the harness.codex block. Load resolves Executable
// relative to the experiment profile without running it.
type HarnessCodexConfig struct {
	Executable         string `json:"executable"`
	ResolvedExecutable string `json:"-"`
}

// HarnessPluginConfig selects one portable plugin package by its catalog
// name. SecretEnv maps environment variables of the package's MCP command
// servers to host variables, as harness.mcp_servers secret_env does: the
// values reach the servers through private files and never the profile,
// rendered configuration, or results.
type HarnessPluginConfig struct {
	Name      string            `json:"name"`
	SecretEnv map[string]string `json:"secret_env,omitempty"`
}

// HarnessHermesConfig is the harness.hermes block. It is valid only with
// harness.type "hermes" and must set at least one field.
type HarnessHermesConfig struct {
	// ExtraBody is an opaque JSON object that Hermes merges into every chat
	// request (custom_providers[].extra_body in config.yaml). It is kept as
	// raw bytes: ARIES validates its shape, its ${NAME} references, and the
	// absence of credential-bearing fields, but never interprets its keys.
	ExtraBody json.RawMessage `json:"extra_body,omitempty"`
}

// HarnessCompactionConfig controls Hermes's context compaction. Hermes
// compacts when the prompt reaches max(context_length * threshold, 64K),
// raised to 75% of windows under 512K. ThresholdTokens is an absolute cap
// that Hermes applies after those floors (compression.threshold_tokens in
// config.yaml), so it is the one knob that sets an exact trigger on a
// large-window model. Enabled false turns compaction off.
type HarnessCompactionConfig struct {
	Enabled         *bool `json:"enabled,omitempty"`
	ThresholdTokens int   `json:"threshold_tokens,omitempty"`
}

// extraBodyPlaceholders are the only ${NAME} references
// harness.hermes.extra_body may carry. Hermes expands every ${NAME} in its
// configuration from the process environment, and the Hermes harness exports
// exactly these two names into the container, so any other reference would
// either stay literal or pull a value, such as the credential, into request
// bodies.
var extraBodyPlaceholders = map[string]bool{"ARIES_RUN_ID": true, "ARIES_TASK_ID": true}

var placeholderPattern = regexp.MustCompile(`\$\{([^}]*)\}`)

// credentialFieldNames are field names that carry a credential in common
// request and gateway schemas, compared after lowercasing and dropping "_",
// "-", and ".". A profile is rejected when harness.hermes.extra_body contains
// one at any depth: the object is written into the retained config.yaml and
// sent with every request, and model keys stay out of JSON profiles. Exact
// names rather than substrings, so max_tokens and threshold_tokens pass.
var credentialFieldNames = map[string]bool{
	"accesstoken": true, "apikey": true, "apitoken": true, "auth": true, "authorization": true,
	"authtoken": true, "bearer": true, "bearertoken": true, "clientsecret": true, "credential": true,
	"credentials": true, "key": true, "passwd": true, "password": true, "privatekey": true,
	"refreshtoken": true, "secret": true, "sessiontoken": true, "token": true, "xapikey": true,
}

// findCredentialField walks a decoded JSON value and returns the dotted path
// of the first credential-bearing field name, or "" when there is none. Keys
// are visited in sorted order so the reported path is stable.
func findCredentialField(value any, path string) string {
	switch typed := value.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			child := path + "." + key
			normalized := strings.NewReplacer("_", "", "-", "", ".", "").Replace(strings.ToLower(key))
			if credentialFieldNames[normalized] {
				return child
			}
			if found := findCredentialField(typed[key], child); found != "" {
				return found
			}
		}
	case []any:
		for index, element := range typed {
			if found := findCredentialField(element, path+"["+strconv.Itoa(index)+"]"); found != "" {
				return found
			}
		}
	}
	return ""
}

// HarnessWebSearchConfig is an OpenClaw/Hermes-only concept (see
// (*HarnessConfig).validate), same as Realtime above: it lives on the shared
// struct rather than a type-specific sub-block, gated by an explicit type
// check instead of a nested namespace.
type HarnessWebSearchConfig struct {
	Enabled          bool   `json:"enabled,omitempty"`
	ExtractAPIKeyEnv string `json:"extract_api_key_env,omitempty"`
}

// HarnessSubagentsConfig controls native delegation (see
// (*HarnessConfig).validate). Under OpenClaw,
// disabling denies its sessions_spawn/sessions_yield tools, because ARIES's
// harness protocol has no continuation mechanism to relay async sub-agent
// completions back to a single-turn request. Under Hermes, disabling removes
// its delegate_task tool via disabled_toolsets; Hermes's delegation blocks
// and returns within the same tool call, so it has no equivalent protocol
// hazard — disabling it there is purely a cost/determinism control. Under
// Codex, enabling turns on multi-agent V2 with Codex's own proactive
// delegation prompt, and children inherit the parent model and remote tools.
// Enabled is a pointer so "unset" (defaults to enabled, matching each
// harness's own default) is distinguishable from an explicit "false" (e.g.
// Deep Research Bench, which opts out since subagent spawning isn't useful
// for its single-report task shape and adds uncontrolled cost).
//
// MaxConcurrent bounds how many subagents may run at once without disabling
// subagents outright: OpenClaw's agents.defaults.subagents.maxConcurrent,
// Hermes's delegation.max_concurrent_children, or Codex's
// agents.max_concurrent_threads_per_session (children, excluding the parent).
// Zero leaves each harness's own built-in default in place.
type HarnessSubagentsConfig struct {
	Enabled       *bool `json:"enabled,omitempty"`
	MaxConcurrent int   `json:"max_concurrent,omitempty"`
}

type HarnessRealtimeConfig struct {
	AgentQuestionTemplate string            `json:"agent_question_template,omitempty"`
	TTS                   RealtimeTTSConfig `json:"tts,omitempty"`
	ChunkDurationText     string            `json:"chunk_duration,omitempty"`
	ListenDurationText    string            `json:"listen_duration,omitempty"`
	QuietDurationText     string            `json:"quiet_duration,omitempty"`
	AgentWaitDurationText string            `json:"agent_wait_duration,omitempty"`
	ToolCallTimeoutText   string            `json:"tool_call_timeout,omitempty"`
	TrailingSilenceMillis int               `json:"trailing_silence_ms,omitempty"`
	Provider              string            `json:"provider,omitempty"`
	Model                 string            `json:"model,omitempty"`
	Voice                 string            `json:"voice,omitempty"`
	ReasoningEffort       string            `json:"reasoning_effort,omitempty"`
	IncludeEvents         bool              `json:"include_events,omitempty"`
	ChunkDuration         time.Duration     `json:"-"`
	ListenDuration        time.Duration     `json:"-"`
	QuietDuration         time.Duration     `json:"-"`
	AgentWaitDuration     time.Duration     `json:"-"`
	ToolCallTimeout       time.Duration     `json:"-"`
}

type RealtimeTTSConfig struct {
	Provider     string        `json:"provider,omitempty"`
	BaseURL      string        `json:"base_url,omitempty"`
	APIKeyEnv    string        `json:"api_key_env,omitempty"`
	Model        string        `json:"model,omitempty"`
	Voice        string        `json:"voice,omitempty"`
	Instructions string        `json:"instructions,omitempty"`
	Speed        *float64      `json:"speed,omitempty"`
	TimeoutText  string        `json:"timeout,omitempty"`
	Timeout      time.Duration `json:"-"`
}

type HarnessVoiceTranscribeConfig struct {
	HarnessRealtimeConfig
	STT VoiceSTTConfig `json:"stt,omitempty"`
}

// Voice-frontend conditions: where the task's tools are called.
const (
	// VoiceFrontendDelegated: the frontend delegates to the agent, which calls the tools.
	VoiceFrontendDelegated = "delegated"
	// VoiceFrontendFrontendDirect: the frontend calls the task's MCP tools itself; no agent runs.
	VoiceFrontendFrontendDirect = "frontend-direct"
	// VoiceFrontendBackendDirect: the text instruction goes straight to the agent
	// through the Gateway, bypassing the frontend; a control condition.
	VoiceFrontendBackendDirect = "backend-direct"
)

// HarnessVoiceFrontendConfig is the harness.voice_frontend block.
type HarnessVoiceFrontendConfig struct {
	Condition string                   `json:"condition,omitempty"`
	Frontend  VoiceFrontendModelConfig `json:"frontend"`
	// TTS synthesizes the text instruction of a task that has no audio.
	TTS RealtimeTTSConfig `json:"tts,omitempty"`
	// ListenAfter bounds how long the session continues after the
	// instruction audio ends; the agent timeout bounds the whole session.
	ListenAfterText string        `json:"listen_after,omitempty"`
	ListenAfter     time.Duration `json:"-"`
	// QuietDuration is the silence that ends the session once no delegated
	// work remains.
	QuietDurationText string        `json:"quiet_duration,omitempty"`
	QuietDuration     time.Duration `json:"-"`
}

// VoiceFrontendModelConfig selects the realtime model behind the frontend.
type VoiceFrontendModelConfig struct {
	// Provider is a qwen-audio-agent realtime provider: openai or dashscope.
	Provider  string `json:"provider"`
	Model     string `json:"model,omitempty"`
	BaseURL   string `json:"base_url,omitempty"`
	APIKeyEnv string `json:"api_key_env,omitempty"`
	Voice     string `json:"voice,omitempty"`
	// Instructions replaces the frontend persona's instructions, for a
	// benchmark whose method prescribes a system prompt.
	Instructions string `json:"instructions,omitempty"`
}

// dashscopeFrontendModels are the DashScope realtime models in the pinned
// qwen-audio-agent catalog (shared/realtime-models/dashscope.mjs); the
// Gateway's default is qwen-audio-3.1-realtime-plus.
var dashscopeFrontendModels = map[string]bool{
	"qwen-audio-3.1-realtime-plus":  true,
	"qwen-audio-3.1-realtime-flash": true,
	"qwen-audio-3.0-realtime-plus":  true,
	"qwen-audio-3.0-realtime-flash": true,
	"qwen3.8-omni-flash-realtime":   true,
	"qwen3.5-omni-flash-realtime":   true,
	"qwen3.5-omni-plus-realtime":    true,
	dashscopeLiveModel:              true,
}

const dashscopeLiveModel = "qwen-audio-3.1-live"

func (voice *HarnessVoiceFrontendConfig) validate() error {
	const name = "harness.voice_frontend"
	switch voice.Condition {
	case "":
		voice.Condition = VoiceFrontendDelegated
	case VoiceFrontendDelegated, VoiceFrontendFrontendDirect, VoiceFrontendBackendDirect:
	default:
		return fmt.Errorf("%s.condition must be %s, %s, or %s", name, VoiceFrontendDelegated, VoiceFrontendFrontendDirect, VoiceFrontendBackendDirect)
	}
	frontend := &voice.Frontend
	switch frontend.Provider {
	case "openai":
		if frontend.APIKeyEnv == "" {
			frontend.APIKeyEnv = "OPENAI_API_KEY"
		}
		// The pinned qwen-audio-agent release gives any model outside its
		// catalog no audio input and no function calling, so the frontend
		// would neither hear the task nor delegate it; gpt-live-1 is in the
		// catalog but cannot call functions. Its only usable OpenAI model:
		if frontend.Model != "" && frontend.Model != "gpt-realtime-2.1" {
			return fmt.Errorf("%s.frontend.model %q cannot hear audio and delegate in the pinned qwen-audio-agent; use gpt-realtime-2.1", name, frontend.Model)
		}
	case "dashscope":
		if frontend.APIKeyEnv == "" {
			frontend.APIKeyEnv = "DASHSCOPE_API_KEY"
		}
		// As for OpenAI, a model outside the pinned catalog gets no audio
		// input and no function calling. The Live model delegates through
		// the Gateway's native Client delegation, not frontend function
		// calls, so it cannot call the task's MCP tools in frontend-direct.
		if frontend.Model != "" && !dashscopeFrontendModels[frontend.Model] {
			return fmt.Errorf("%s.frontend.model %q is not in the pinned qwen-audio-agent DashScope catalog, so it cannot hear audio or delegate", name, frontend.Model)
		}
		if voice.Condition == VoiceFrontendFrontendDirect && frontend.Model == dashscopeLiveModel {
			return fmt.Errorf("%s.frontend.model %q cannot call frontend tools, so it cannot run %s", name, frontend.Model, VoiceFrontendFrontendDirect)
		}
	default:
		return fmt.Errorf("%s.frontend.provider must be openai or dashscope", name)
	}
	if !validEnvName(frontend.APIKeyEnv) {
		return fmt.Errorf("%s.frontend.api_key_env must be an environment variable name", name)
	}
	// These become single-quoted, single-line values in the frontend's
	// launcher, which rejects the same characters.
	for _, value := range []string{frontend.Model, frontend.BaseURL, frontend.Voice} {
		if strings.ContainsAny(value, "\x00\r\n'") {
			return fmt.Errorf("%s.frontend model, base_url and voice must be single-line values without apostrophes", name)
		}
	}
	if strings.ContainsRune(frontend.Instructions, 0) {
		return fmt.Errorf("%s.frontend.instructions contains an invalid NUL byte", name)
	}
	if frontend.BaseURL != "" {
		parsed, err := url.Parse(frontend.BaseURL)
		if err != nil || (parsed.Scheme != "wss" && parsed.Scheme != "ws") || parsed.Host == "" {
			return fmt.Errorf("%s.frontend.base_url must be a ws or wss URL", name)
		}
	}
	if err := voice.TTS.validateNamed(name + ".tts"); err != nil {
		return err
	}
	var err error
	if voice.ListenAfter, err = parseOptionalPositiveDuration(name+".listen_after", voice.ListenAfterText); err != nil {
		return err
	}
	if voice.QuietDuration, err = parseOptionalPositiveDuration(name+".quiet_duration", voice.QuietDurationText); err != nil {
		return err
	}
	return nil
}

type VoiceSTTConfig struct {
	Provider    string        `json:"provider,omitempty"`
	Model       string        `json:"model,omitempty"`
	Language    string        `json:"language,omitempty"`
	TimeoutText string        `json:"timeout,omitempty"`
	Timeout     time.Duration `json:"-"`
}

type SandboxConfig struct {
	// Type accepts the legacy Docker selector during normalization.
	Type       string           `json:"type,omitempty"`
	Deployment DeploymentConfig `json:"deployment,omitempty"`
}

type BridgeConfig struct {
	Deployment DeploymentConfig `json:"deployment,omitempty"`
	Mode       string           `json:"mode,omitempty"`
	Type       string           `json:"type"`
	// RetainRawLog keeps the bridge's byte-level <transport>_raw.log
	// (ssh_raw.log or grpc_raw.log). It defaults to false because that log is
	// the largest artifact a run writes and captures raw wire commands, request
	// payloads, and binary stdin; profiles that need that forensic record must
	// opt in by setting it true.
	RetainRawLog *bool `json:"retain_raw_log,omitempty"`
}

// RetainBridgeRawLog reports whether <transport>_raw.log should be written,
// defaulting to false when a profile does not mention it.
func (c BridgeConfig) RetainBridgeRawLog() bool {
	return c.RetainRawLog != nil && *c.RetainRawLog
}

func (c Config) CoreModel() core.ModelConfig {
	return c.Model.coreModel(c.Runtime.Backend)
}

func (m ProfileModel) coreModel(provider string) core.ModelConfig {
	return core.ModelConfig{
		Provider: provider, BaseURL: m.BaseURL, Model: m.ID, APIKeyEnv: m.APIKeyEnv,
		ContextLength: m.ContextLength, MaxTokens: m.MaxTokens, Temperature: m.Temperature,
		ReasoningEffort: m.ReasoningEffort,
	}
}

// Versions contains the upstream version selections shared by profiles.
type Versions struct {
	Bridge            BridgeVersions            `json:"bridge"`
	TerminalBench2    TerminalBench2Versions    `json:"terminalbench2"`
	DeepResearchBench DeepResearchBenchVersions `json:"deepresearchbench"`
	SWEAtlas          SWEAtlasVersions          `json:"sweatlasqa"`
	SWEbenchPro       SWEbenchProVersions       `json:"swebenchpro"`
	Toolathlon        ToolathlonVersions        `json:"toolathlon,omitempty"`
	FDBv3             FDBv3Versions             `json:"fdbv3,omitempty"`
	OpenClaw          OpenClawVersions          `json:"openclaw"`
	Hermes            HermesVersions            `json:"hermes"`
	Codex             CodexVersions             `json:"codex,omitempty"`
	DSH               DSHVersions               `json:"dsh,omitempty"`
	// Plugins pins portable plugin packages by name; a profile selects them
	// with harness.plugins. The name must equal the package manifest's name.
	Plugins map[string]PluginVersions `json:"plugins,omitempty"`
	// QwenAudioAgent is the qwen-audio-agent npm release every harness's
	// voice-frontend image adds.
	QwenAudioAgent string `json:"qwen_audio_agent,omitempty"`
}

// CodexVersions pins the Codex harness image and the exact CLI release the
// profile's executable must report. Like the Hermes image, the section is
// required only when a profile selects the codex harness.
type CodexVersions struct {
	Image   string `json:"image"`
	Version string `json:"version"`
	// Node, NodeSHA256 and CodexACP pin what the voice-frontend image adds
	// to Image: Node's official tarball (its SHA-256 by Go architecture)
	// and the codex-acp adapter release. Only voice-frontend mode needs them.
	Node       string             `json:"node,omitempty"`
	NodeSHA256 CodexNodeChecksums `json:"node_sha256,omitempty"`
	CodexACP   string             `json:"codex_acp,omitempty"`
}

// CodexNodeChecksums are the SHA-256 digests of Node's official Linux
// tarballs, by Go architecture.
type CodexNodeChecksums struct {
	AMD64 string `json:"amd64,omitempty"`
	ARM64 string `json:"arm64,omitempty"`
}

// DSHVersions pins the Node base and matching published harness/provider version.
type DSHVersions struct {
	Image   string `json:"image"`
	Version string `json:"version"`
}

// PluginVersions pins one portable plugin package (Agent Plugins 1.0.0):
// either a Git repository at an exact revision, with the package optionally
// in a subdirectory, or a local directory relative to the versions file.
type PluginVersions struct {
	RepositoryURL string `json:"repository_url,omitempty"`
	Revision      string `json:"revision,omitempty"`
	Subdirectory  string `json:"subdirectory,omitempty"`
	Path          string `json:"path,omitempty"`
	// ResolvedPath is Path made absolute against the versions file's
	// directory by LoadVersions.
	ResolvedPath string `json:"-"`
}

// ToolathlonVersions pins the Toolathlon checkout. Like the Hermes image, a
// catalog predating the adapter stays valid: the pin is required only when a
// profile selects the toolathlon benchmark (see validateBenchmarkType).
type ToolathlonVersions struct {
	RepositoryURL string `json:"repository_url"`
	Revision      string `json:"revision"`
}

// FDBv3Versions pins Full-Duplex-Bench v3: the upstream code archive and
// data archive by SHA-256, and what its two derived images install. Like
// the Toolathlon pin, it is required only when a profile selects fdbv3.
type FDBv3Versions struct {
	CodeURL          string `json:"code_url"`
	CodeRevision     string `json:"code_revision"`
	CodeSHA256       string `json:"code_sha256"`
	DataURL          string `json:"data_url"`
	DataSHA256       string `json:"data_sha256"`
	BaseImage        string `json:"base_image"`
	MCP              string `json:"mcp"`
	Torch            string `json:"torch"`
	NeMoToolkit      string `json:"nemo_toolkit"`
	OpenAI           string `json:"openai"`
	Pydub            string `json:"pydub"`
	PythonDotenv     string `json:"python_dotenv"`
	ASRModel         string `json:"asr_model"`
	ASRModelRevision string `json:"asr_model_revision"`
	ASRModelSHA256   string `json:"asr_model_sha256"`
}

func (v FDBv3Versions) validate() error {
	for name, value := range map[string]string{"code_url": v.CodeURL, "data_url": v.DataURL} {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
			return fmt.Errorf("fdbv3.%s must be a credential-free HTTPS URL", name)
		}
	}
	for name, value := range map[string]string{"code_revision": v.CodeRevision, "asr_model_revision": v.ASRModelRevision} {
		if !isHex(value, 40) || strings.ToLower(value) != value {
			return fmt.Errorf("fdbv3.%s must be a full 40-character lowercase commit SHA", name)
		}
	}
	for name, value := range map[string]string{"code_sha256": v.CodeSHA256, "data_sha256": v.DataSHA256, "asr_model_sha256": v.ASRModelSHA256} {
		if !isHex(value, 64) || strings.ToLower(value) != value {
			return fmt.Errorf("fdbv3.%s must be a lowercase SHA-256 hex digest", name)
		}
	}
	if err := containerimage.ValidatePinnedTagOnly(v.BaseImage); err != nil {
		return fmt.Errorf("fdbv3.base_image: %w", err)
	}
	for name, value := range map[string]string{"mcp": v.MCP, "torch": v.Torch, "nemo_toolkit": v.NeMoToolkit, "openai": v.OpenAI, "pydub": v.Pydub, "python_dotenv": v.PythonDotenv} {
		if !validPluginVersion(value) {
			return fmt.Errorf("fdbv3.%s must be a dotted release number", name)
		}
	}
	if owner, model, ok := strings.Cut(v.ASRModel, "/"); !ok || owner == "" || model == "" || strings.ContainsAny(v.ASRModel, " \t\r\n\x00") || strings.Count(v.ASRModel, "/") != 1 {
		return errors.New("fdbv3.asr_model must be a Hugging Face repository ID owner/name")
	}
	return nil
}

type TerminalBench2Versions struct {
	RepositoryURL string `json:"repository_url"`
	Revision      string `json:"revision"`
}

type DeepResearchBenchVersions struct {
	RepositoryURL string `json:"repository_url"`
	Revision      string `json:"revision"`
}

type SWEAtlasVersions struct {
	RepositoryURL string `json:"repository_url"`
	Revision      string `json:"revision"`
}

type SWEbenchProVersions struct {
	DatasetRepositoryURL   string `json:"dataset_repository_url"`
	DatasetRevision        string `json:"dataset_revision"`
	EvaluatorRepositoryURL string `json:"evaluator_repository_url"`
	EvaluatorRevision      string `json:"evaluator_revision"`
}

type BridgeVersions struct {
	Image     string `json:"image"`
	BaseImage string `json:"base_image"`

	// KubernetesBaseImage is the base k8s/publish-images.sh builds the
	// Kubernetes bridge on. It supplies kubectl, so its version follows the
	// Kubernetes version the pinned Invitro checkout installs.
	KubernetesBaseImage string `json:"kubernetes_base_image,omitempty"`
}

type OpenClawVersions struct {
	Image string `json:"image"`
}

type HermesVersions struct {
	Image      string                   `json:"image"`
	OTelPlugin HermesOTelPluginVersions `json:"otel_plugin"`
	// GRPCIO is the grpcio release the ARIES Hermes image installs for the
	// ARIES Hermes plugin.
	GRPCIO string `json:"grpcio"`
}

type HermesOTelPluginVersions struct {
	RepositoryURL string `json:"repository_url"`
	Version       string `json:"version"`
	Revision      string `json:"revision"`
}

// Load reads and strictly validates one JSON experiment file.
func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("open experiment config: %w", err)
	}
	defer f.Close()

	cfg, err := Decode(f)
	if err != nil {
		return Config{}, fmt.Errorf("decode experiment config %q: %w", path, err)
	}
	versionsPath := cfg.VersionsFile
	if !filepath.IsAbs(versionsPath) {
		versionsPath = filepath.Join(filepath.Dir(path), versionsPath)
	}
	versions, err := LoadVersions(versionsPath)
	if err != nil {
		return Config{}, fmt.Errorf("load version pins: %w", err)
	}
	cfg.Versions = versions
	// Versions are validated before the profile's benchmark type is known,
	// so the optional Toolathlon pin is required here, once both are loaded.
	if cfg.Benchmark.Type == "toolathlon" {
		if err := validateRepositoryPin("toolathlon", versions.Toolathlon.RepositoryURL, versions.Toolathlon.Revision); err != nil {
			return Config{}, fmt.Errorf("load version pins: %w", err)
		}
	}
	if cfg.Benchmark.Type == "fdbv3" {
		if err := versions.FDBv3.validate(); err != nil {
			return Config{}, fmt.Errorf("load version pins: %w", err)
		}
	}
	if cfg.Harness.Type == "codex" {
		if _, err := versions.HarnessImage("codex"); err != nil {
			return Config{}, fmt.Errorf("load version pins: %w", err)
		}
		resolved := cfg.Harness.Codex.Executable
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(filepath.Dir(path), resolved)
		}
		resolved, err = filepath.Abs(resolved)
		if err != nil {
			return Config{}, fmt.Errorf("resolve Codex executable: %w", err)
		}
		cfg.Harness.Codex.ResolvedExecutable = resolved
	}
	for _, plugin := range cfg.Harness.Plugins {
		if _, ok := versions.Plugins[plugin.Name]; !ok {
			return Config{}, fmt.Errorf("harness.plugins: %q is not pinned in the version catalog's plugins", plugin.Name)
		}
	}
	if cfg.OverridesFile != "" {
		overridesPath := cfg.OverridesFile
		if !filepath.IsAbs(overridesPath) {
			overridesPath = filepath.Join(filepath.Dir(path), overridesPath)
		}
		overrides, err := LoadRuntimeOverrides(overridesPath)
		if err != nil {
			return Config{}, fmt.Errorf("load runtime overrides: %w", err)
		}
		cfg.Overrides = overrides
	}
	if cfg.Runtime.Config.File != "" {
		resolved := cfg.Runtime.Config.File
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(filepath.Dir(path), resolved)
		}
		resolved, err = filepath.Abs(resolved)
		if err != nil {
			return Config{}, fmt.Errorf("resolve runtime config file: %w", err)
		}
		cfg.Runtime.Config.ResolvedFile = resolved
	}
	return cfg, nil
}

// LoadRuntimeOverrides reads one dedicated strict runtime override document.
func LoadRuntimeOverrides(path string) (RuntimeOverrides, error) {
	f, err := os.Open(path)
	if err != nil {
		return RuntimeOverrides{}, fmt.Errorf("open runtime overrides %q: %w", path, err)
	}
	defer f.Close()
	var overrides RuntimeOverrides
	if err := decodeStrictJSON(f, &overrides, "runtime overrides"); err != nil {
		return RuntimeOverrides{}, fmt.Errorf("decode runtime overrides %q: %w", path, err)
	}
	if err := overrides.validate(); err != nil {
		return RuntimeOverrides{}, fmt.Errorf("validate runtime overrides %q: %w", path, err)
	}
	return overrides, nil
}

func (o *RuntimeOverrides) validate() error {
	if err := validateResources("harness_resources", o.HarnessResources); err != nil {
		return err
	}
	if err := validateResources("agent_sandbox_resources", o.AgentSandboxResources); err != nil {
		return err
	}
	var err error
	if o.AgentTimeout, err = secondsDuration("agent_timeout_seconds", o.AgentTimeoutSeconds); err != nil {
		return err
	}
	if o.VerifierTimeoutFloor, err = secondsDuration("verifier_timeout_floor_seconds", o.VerifierTimeoutFloorSeconds); err != nil {
		return err
	}
	return nil
}

// secondsDuration converts an optional positive seconds value into a duration.
func secondsDuration(name string, seconds *float64) (*time.Duration, error) {
	if seconds == nil {
		return nil, nil
	}
	scaled := *seconds * float64(time.Second)
	if *seconds <= 0 || math.IsNaN(*seconds) || math.IsInf(*seconds, 0) || scaled >= math.Exp2(63) {
		return nil, fmt.Errorf("%s must be finite, positive, and convert to nanoseconds below 2^63", name)
	}
	duration := time.Duration(scaled)
	if duration <= 0 {
		return nil, fmt.Errorf("%s must be finite, positive, and convert to a positive duration below 2^63 nanoseconds", name)
	}
	return &duration, nil
}

// validateResources checks one container's overrides. Zero removes that
// dimension's limit.
func validateResources(name string, resources ResourceOverrides) error {
	if resources.CPU != nil {
		scaled := *resources.CPU * 1e9
		if *resources.CPU < 0 || math.IsNaN(*resources.CPU) || math.IsInf(*resources.CPU, 0) || scaled >= math.Exp2(63) {
			return fmt.Errorf("%s.cpu must be finite, nonnegative (zero is unlimited), and convert to NanoCPUs below 2^63", name)
		}
	}
	if resources.MemoryMB != nil && (*resources.MemoryMB < 0 || int64(*resources.MemoryMB) > math.MaxInt64>>20) {
		return fmt.Errorf("%s.memory_mb must be nonnegative (zero is unlimited) and no greater than %d", name, int64(math.MaxInt64)>>20)
	}
	return nil
}

// Decode rejects unknown fields and trailing JSON values.
func Decode(r io.Reader) (Config, error) {
	cfg := Config{Execution: ExecutionConfig{Concurrency: 1}}
	if err := decodeStrictJSON(r, &cfg, "experiment config"); err != nil {
		return Config{}, err
	}

	if cfg.OutputDir == "" {
		cfg.OutputDir = defaultOutputDir
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadVersions reads one strict version pin catalog.
func LoadVersions(path string) (Versions, error) {
	f, err := os.Open(path)
	if err != nil {
		return Versions{}, fmt.Errorf("open version pins %q: %w", path, err)
	}
	defer f.Close()
	versions, err := DecodeVersions(f)
	if err != nil {
		return Versions{}, fmt.Errorf("decode version pins %q: %w", path, err)
	}
	for name, plugin := range versions.Plugins {
		if plugin.Path == "" {
			continue
		}
		resolved := plugin.Path
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(filepath.Dir(path), resolved)
		}
		if plugin.ResolvedPath, err = filepath.Abs(resolved); err != nil {
			return Versions{}, fmt.Errorf("resolve plugins.%s.path: %w", name, err)
		}
		versions.Plugins[name] = plugin
	}
	return versions, nil
}

// DecodeVersions rejects unknown fields and invalid version selections.
func DecodeVersions(r io.Reader) (Versions, error) {
	var versions Versions
	if err := decodeStrictJSON(r, &versions, "version pins"); err != nil {
		return Versions{}, err
	}
	if err := versions.validate(); err != nil {
		return Versions{}, err
	}
	return versions, nil
}

func decodeStrictJSON(r io.Reader, destination any, name string) error {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("%s contains multiple JSON values", name)
		}
		return fmt.Errorf("read trailing JSON: %w", err)
	}
	return nil
}

func (c *Config) validate() error {
	if err := c.NormalizeDeployment(); err != nil {
		return err
	}
	if c.Execution.Concurrency <= 0 {
		return errors.New("execution.concurrency must be positive")
	}
	if c.Execution.LoopDuration != "" {
		loop, err := time.ParseDuration(c.Execution.LoopDuration)
		if err != nil || loop <= 0 {
			return errors.New("execution.loop_duration must be a positive Go duration")
		}
		c.Execution.Loop = loop
	}
	if (c.Execution.ArrivalsFile != "") != (c.Execution.ArrivalRatePerMin != 0) {
		return errors.New("execution.arrivals_file and execution.arrival_rate_per_min must be set together")
	}
	if c.Execution.ArrivalsFile != "" {
		if !(c.Execution.ArrivalRatePerMin > 0) || math.IsInf(c.Execution.ArrivalRatePerMin, 0) {
			return errors.New("execution.arrival_rate_per_min must be finite and positive")
		}
		if c.Execution.LoopDuration != "" {
			return errors.New("execution.arrivals_file cannot be combined with execution.loop_duration")
		}
	}
	checks := []struct {
		name  string
		value string
	}{
		{"name", c.Name},
		{"versions_file", c.VersionsFile},
		{"benchmark.type", c.Benchmark.Type},
		{"benchmark.root", c.Benchmark.Root},
		{"harness.type", c.Harness.Type},
		{"bridge.type", c.Bridge.Type},
		{"runtime.backend", c.Runtime.Backend},
		{"runtime.mode", c.Runtime.Mode},
		{"model.base_url", c.Model.BaseURL},
		{"model.id", c.Model.ID},
		{"model.api_key_env", c.Model.APIKeyEnv},
		{"output_dir", c.OutputDir},
	}
	for _, check := range checks {
		if strings.TrimSpace(check.value) == "" {
			return fmt.Errorf("%s is required", check.name)
		}
	}
	if c.Runtime.Backend != "deepseek" && c.Runtime.Backend != "sglang" && c.Runtime.Backend != "openai" {
		return errors.New("runtime.backend must be deepseek, sglang, or openai")
	}
	if c.Harness.Mode == "" {
		c.Harness.Mode = "agent"
	}
	if err := c.Harness.validate(); err != nil {
		return err
	}
	// Hermes renders all three settings. Codex renders only context length,
	// and DSH renders context length and max tokens.
	if c.Harness.Type != "hermes" && c.Harness.Type != "codex" && c.Harness.Type != "dsh" && c.Model.ContextLength != 0 {
		return errors.New("model.context_length requires Hermes, Codex, or DSH")
	}
	if c.Harness.Type != "hermes" && c.Harness.Type != "dsh" && c.Model.MaxTokens != 0 {
		return errors.New("model.max_tokens requires Hermes or DSH")
	}
	if c.Harness.Type != "hermes" && c.Model.Temperature != nil {
		return errors.New("model.temperature requires Hermes")
	}
	if c.Harness.Type == "codex" {
		// Codex sends the effort as-is; ultra and persistent are selection
		// modes that Codex rewrites from model metadata.
		switch c.Model.ReasoningEffort {
		case "", "off", "none", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return errors.New("Codex model.reasoning_effort must be off, none, minimal, low, medium, high, xhigh, or max")
		}
	}
	if c.Harness.Type == "codex" && c.Runtime.Backend != "openai" && c.Runtime.Backend != "sglang" {
		return errors.New("Codex requires runtime.backend openai or sglang with Responses API support")
	}
	// Codex's executor staging and per-call exec have run only on Docker.
	if c.Harness.Type == "codex" && (c.Harness.Deployment.Backend != "docker" || c.Sandbox.Deployment.Backend != "docker" || c.Bridge.Deployment.Backend != "docker") {
		return errors.New("Codex is supported only with the docker deployment backend")
	}
	if c.Harness.Type == "dsh" && c.Runtime.Backend != "deepseek" && c.Model.ReasoningEffort != "" {
		return errors.New("DSH does not support OpenAI-compatible reasoning effort")
	}
	if err := c.Model.validateGeneration(); err != nil {
		return err
	}
	if _, err := model.ReasoningBody(c.CoreModel()); err != nil {
		return err
	}
	if c.Model.ReasoningEffort != "" && c.Harness.Hermes != nil {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(c.Harness.Hermes.ExtraBody, &object); err != nil {
			return fmt.Errorf("harness.hermes.extra_body: %w", err)
		}
		for _, key := range []string{"thinking", "reasoning", "reasoning_effort"} {
			if _, exists := object[key]; exists {
				return fmt.Errorf("model.reasoning_effort conflicts with harness.hermes.extra_body.%s", key)
			}
		}
	}
	if c.Harness.Compaction != nil && c.Model.ContextLength > 0 && c.Harness.Compaction.ThresholdTokens >= c.Model.ContextLength {
		return errors.New("harness.compaction.threshold_tokens must be smaller than model.context_length")
	}
	// Hermes merges a custom_providers extra_body only for its "custom"
	// provider, which is how the OpenAI-compatible backends render; under
	// DeepSeek the block would be silently ignored.
	if c.Harness.Hermes != nil && c.Runtime.Backend != "sglang" && c.Runtime.Backend != "openai" {
		return errors.New("harness.hermes.extra_body requires runtime.backend sglang or openai")
	}
	if c.Model.Temperature != nil {
		if c.Runtime.Backend != "sglang" && c.Runtime.Backend != "openai" {
			return errors.New("model.temperature requires runtime.backend sglang or openai for Hermes")
		}
		if c.Harness.Hermes != nil {
			var object map[string]json.RawMessage
			if err := json.Unmarshal(c.Harness.Hermes.ExtraBody, &object); err != nil {
				return fmt.Errorf("harness.hermes.extra_body: %w", err)
			}
			if _, exists := object["temperature"]; exists {
				return errors.New("model.temperature conflicts with harness.hermes.extra_body.temperature")
			}
		}
	}
	if err := c.Runtime.validate(); err != nil {
		return err
	}
	if err := validateExperimentName(c.Name); err != nil {
		return err
	}
	if len(c.Benchmark.Tasks) == 0 {
		return errors.New("benchmark.tasks must contain at least one task ID")
	}
	for i, task := range c.Benchmark.Tasks {
		if strings.TrimSpace(task) == "" {
			return fmt.Errorf("benchmark.tasks[%d] must not be empty", i)
		}
	}

	if c.Runtime.Backend == "sglang" || c.Runtime.Backend == "openai" {
		normalized, err := normalizeV1BaseURL(c.Model.BaseURL)
		if err != nil {
			return fmt.Errorf("model.base_url for %s: %w", c.Runtime.Backend, err)
		}
		c.Model.BaseURL = normalized
	} else if err := validateHTTPBaseURL("model.base_url", c.Model.BaseURL); err != nil {
		return err
	}
	if !validEnvName(c.Model.APIKeyEnv) {
		return errors.New("model.api_key_env must be an environment variable name")
	}
	if err := c.validateBenchmarkType(); err != nil {
		return err
	}
	return nil
}

// validateHTTPBaseURL rejects anything but a credential-free, query-free,
// fragment-free absolute HTTP(S) URL.
func validateHTTPBaseURL(name, value string) error {
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("%s must be an absolute HTTP(S) URL", name)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("%s must not contain credentials, a query, or a fragment", name)
	}
	return nil
}

// validateBenchmarkType enforces which optional profile blocks a given
// benchmark type requires versus forbids. Fields that don't apply to the
// active benchmark type are rejected outright rather than silently ignored.
// An unrecognized benchmark type is intentionally not rejected here: that is
// the wiring layer's ValidateComponents responsibility, so unknown types
// still decode into a Config for that check to inspect and reject.
func (c *Config) validateBenchmarkType() error {
	switch c.Benchmark.Type {
	case "deepresearchbench":
		if c.Benchmark.Environment == nil || strings.TrimSpace(c.Benchmark.Environment.Image) == "" {
			return errors.New("benchmark.environment.image is required for deepresearchbench")
		}
		if judge := c.Benchmark.Judge; judge != nil {
			if err := judge.validate(); err != nil {
				return err
			}
		}
		if fact := c.Benchmark.Fact; fact != nil {
			factModelSpecified := strings.TrimSpace(fact.Provider) != "" || strings.TrimSpace(fact.BaseURL) != "" ||
				strings.TrimSpace(fact.ID) != "" || strings.TrimSpace(fact.APIKeyEnv) != ""
			if factModelSpecified {
				if strings.TrimSpace(fact.Provider) == "" {
					return errors.New("fact.provider is required")
				}
				if err := validateHTTPBaseURL("fact.base_url", fact.BaseURL); err != nil {
					return err
				}
				if strings.TrimSpace(fact.ID) == "" {
					return errors.New("fact.model is required")
				}
				if !validEnvName(fact.APIKeyEnv) {
					return errors.New("fact.api_key_env must be an environment variable name")
				}
			}
			if !validEnvName(fact.JinaAPIKeyEnv) {
				return errors.New("fact.jina_api_key_env must be an environment variable name")
			}
		}
		if c.Benchmark.Toolathlon != nil {
			return errors.New("benchmark.toolathlon must not be set for deepresearchbench")
		}
		return nil
	case "terminalbench2":
		if c.Benchmark.Environment != nil {
			return errors.New("benchmark.environment must not be set for terminalbench2")
		}
		if c.Benchmark.Judge != nil {
			return errors.New("judge must not be set for terminalbench2")
		}
		if c.Benchmark.Fact != nil {
			return errors.New("fact must not be set for terminalbench2")
		}
		if c.Benchmark.Toolathlon != nil {
			return errors.New("benchmark.toolathlon must not be set for terminalbench2")
		}
		return nil
	case "sweatlasqa":
		judge := c.Benchmark.Judge
		if judge == nil {
			return errors.New("benchmark.judge is required for sweatlasqa")
		}
		if err := judge.validate(); err != nil {
			return err
		}
		if c.Benchmark.Environment != nil {
			return errors.New("benchmark.environment must not be set for sweatlasqa")
		}
		if c.Benchmark.Fact != nil {
			return errors.New("fact must not be set for sweatlasqa")
		}
		return nil
	case "swebenchpro":
		if c.Benchmark.Environment != nil {
			return errors.New("benchmark.environment must not be set for swebenchpro")
		}
		if c.Benchmark.Judge != nil {
			return errors.New("judge must not be set for swebenchpro")
		}
		if c.Benchmark.Fact != nil {
			return errors.New("fact must not be set for swebenchpro")
		}
		if c.Benchmark.Toolathlon != nil {
			return errors.New("benchmark.toolathlon must not be set for swebenchpro")
		}
		return nil
	case "toolathlon":
		if c.Benchmark.Environment == nil || strings.TrimSpace(c.Benchmark.Environment.Image) == "" {
			return errors.New("benchmark.environment.image is required for toolathlon")
		}
		if c.Benchmark.Judge != nil {
			return errors.New("judge must not be set for toolathlon")
		}
		if c.Benchmark.Fact != nil {
			return errors.New("fact must not be set for toolathlon")
		}
		if settings := c.Benchmark.Toolathlon; settings != nil {
			if settings.GatewayPort != 0 && (settings.GatewayPort < 1024 || settings.GatewayPort > 65535) {
				return errors.New("benchmark.toolathlon.gateway_port must be between 1024 and 65535")
			}
			if settings.MaxSteps < 0 {
				return errors.New("benchmark.toolathlon.max_steps must be positive")
			}
			if settings.AppHost != "" && !validHostName(settings.AppHost) {
				return errors.New("benchmark.toolathlon.app_host must be a hostname or IP address")
			}
			for field, variable := range settings.CredentialsEnv {
				if !validEnvName(field) {
					return fmt.Errorf("benchmark.toolathlon.credentials_env key %q must be a token field name", field)
				}
				if !validEnvName(variable) {
					return fmt.Errorf("benchmark.toolathlon.credentials_env[%q] must name an environment variable", field)
				}
			}
			for file, variable := range settings.CredentialFilesEnv {
				if !strings.HasPrefix(file, "configs/") || strings.Contains(file, "..") {
					return fmt.Errorf("benchmark.toolathlon.credential_files_env key %q must be a path under configs/", file)
				}
				if !validEnvName(variable) {
					return fmt.Errorf("benchmark.toolathlon.credential_files_env[%q] must name an environment variable", file)
				}
			}
		}
		return nil
	case "fdbv3":
		// FDB-v3 tasks are human recordings the harness must play, and only
		// the voice-frontend mode records the spoken reply FDB-v3 scores.
		if c.Harness.Mode != "voice-frontend" {
			return fmt.Errorf("benchmark type \"fdbv3\" requires harness.mode \"voice-frontend\", not %q: its tasks are audio recordings and its score needs the recorded spoken response", c.Harness.Mode)
		}
		// backend-direct submits a text instruction and plays nothing; FDB-v3
		// tasks have only a recording.
		if voice := c.Harness.VoiceFrontend; voice != nil && voice.Condition == "backend-direct" {
			return errors.New("harness.voice_frontend.condition \"backend-direct\" cannot run fdbv3: its tasks are recordings without a text instruction, and nothing would be played or recorded")
		}
		judge := c.Benchmark.Judge
		if judge == nil {
			return errors.New("benchmark.judge is required for fdbv3 (set enabled false to score without upstream's LLM judge)")
		}
		if err := judge.validate(); err != nil {
			return err
		}
		if judge.Enabled == nil || *judge.Enabled {
			// Upstream's scripts call gpt-4o through the OpenAI client with
			// fixed temperature and max_tokens; only the endpoint and key vary.
			if judge.ID != FDBv3JudgeModel {
				return fmt.Errorf("benchmark.judge.id must be %q for fdbv3: upstream's judge model is fixed", FDBv3JudgeModel)
			}
			if judge.ReasoningEffort != "" || judge.MaxTokens != 0 || judge.Temperature != nil {
				return errors.New("benchmark.judge reasoning_effort, max_tokens and temperature must be unset for fdbv3: upstream fixes them")
			}
		}
		if c.Benchmark.Environment != nil {
			return errors.New("benchmark.environment must not be set for fdbv3")
		}
		if c.Benchmark.Fact != nil {
			return errors.New("fact must not be set for fdbv3")
		}
		if c.Benchmark.Toolathlon != nil {
			return errors.New("benchmark.toolathlon must not be set for fdbv3")
		}
		return nil
	default:
		return nil
	}
}

// FDBv3JudgeModel is the judge model FDB-v3's evaluation scripts call.
const FDBv3JudgeModel = "gpt-4o"

// validateHermesBlocks rejects the Hermes-only blocks under another harness
// and checks their values. Empty blocks are rejected rather than ignored so a
// profile never carries a block that changes nothing.
func (h *HarnessConfig) validateHermesBlocks() error {
	if h.Compaction != nil {
		if h.Type != "hermes" {
			return errors.New("harness.compaction requires Hermes")
		}
		if h.Compaction.Enabled == nil && h.Compaction.ThresholdTokens == 0 {
			return errors.New("harness.compaction must set enabled or threshold_tokens")
		}
		if h.Compaction.ThresholdTokens < 0 {
			return errors.New("harness.compaction.threshold_tokens must be positive")
		}
	}
	if h.Hermes != nil {
		if h.Type != "hermes" {
			return errors.New("harness.hermes requires Hermes")
		}
		if len(h.Hermes.ExtraBody) == 0 {
			return errors.New("harness.hermes must set extra_body")
		}
		var object map[string]any
		if err := json.Unmarshal(h.Hermes.ExtraBody, &object); err != nil || len(object) == 0 {
			return errors.New("harness.hermes.extra_body must be a non-empty JSON object")
		}
		if field := findCredentialField(object, "harness.hermes.extra_body"); field != "" {
			return fmt.Errorf("%s is named like a credential; model keys stay out of JSON profiles", field)
		}
		for _, match := range placeholderPattern.FindAllSubmatch(h.Hermes.ExtraBody, -1) {
			if !extraBodyPlaceholders[string(match[1])] {
				return fmt.Errorf("harness.hermes.extra_body may reference only ${ARIES_RUN_ID} and ${ARIES_TASK_ID}, not ${%s}", match[1])
			}
		}
	}
	return nil
}

func (h *HarnessConfig) validate() error {
	if h.Mode == "" {
		h.Mode = "agent"
	}
	if h.Codex != nil {
		if h.Type != "codex" {
			return errors.New("harness.codex requires Codex")
		}
		if strings.TrimSpace(h.Codex.Executable) == "" || strings.ContainsRune(h.Codex.Executable, 0) {
			return errors.New("harness.codex.executable must name a nonempty, NUL-free executable path")
		}
	} else if h.Type == "codex" {
		return errors.New("harness.codex.executable is required for Codex")
	}
	if h.Type == "codex" && h.Mode != "agent" && h.Mode != "voice-frontend" {
		return errors.New("Codex supports only harness.mode agent or voice-frontend")
	}
	if err := h.validateHermesBlocks(); err != nil {
		return err
	}
	if h.WebSearch.Enabled && h.Type != "openclaw" && h.Type != "hermes" {
		return errors.New("harness.web_search requires OpenClaw or Hermes")
	}
	if h.WebSearch.ExtractAPIKeyEnv != "" {
		if h.Type != "openclaw" && h.Type != "hermes" {
			return errors.New("harness.web_search.extract_api_key_env requires OpenClaw or Hermes")
		}
		if !h.WebSearch.Enabled {
			return errors.New("harness.web_search.extract_api_key_env requires harness.web_search.enabled")
		}
		if !validEnvName(h.WebSearch.ExtractAPIKeyEnv) {
			return errors.New("harness.web_search.extract_api_key_env must be an environment variable name")
		}
	}
	if h.Subagents.Enabled != nil && h.Type != "openclaw" && h.Type != "hermes" && h.Type != "codex" && h.Type != "dsh" {
		return errors.New("harness.subagents.enabled requires OpenClaw, Hermes, Codex, or DSH")
	}
	if h.Subagents.MaxConcurrent != 0 {
		if h.Type != "openclaw" && h.Type != "hermes" && h.Type != "codex" {
			return errors.New("harness.subagents.max_concurrent requires OpenClaw, Hermes, or Codex")
		}
		if h.Subagents.MaxConcurrent < 0 {
			return errors.New("harness.subagents.max_concurrent must be positive")
		}
	}
	if h.Subagents.Enabled == nil && (h.Type == "openclaw" || h.Type == "hermes" || h.Type == "codex" || h.Type == "dsh") {
		enabled := true
		h.Subagents.Enabled = &enabled
	}
	if len(h.MCPServers) > 0 {
		if h.Type != "openclaw" && h.Type != "hermes" {
			return errors.New("harness.mcp_servers requires OpenClaw or Hermes")
		}
		seenMCPServers := make(map[string]bool, len(h.MCPServers))
		for _, server := range h.MCPServers {
			if seenMCPServers[server.Name] {
				return fmt.Errorf("duplicate MCP server name %q", server.Name)
			}
			seenMCPServers[server.Name] = true
			if err := core.ValidateMCPServer(server); err != nil {
				return fmt.Errorf("harness.mcp_servers: %w", err)
			}
		}
	}
	if len(h.Plugins) > 0 {
		if h.Type != "openclaw" && h.Type != "hermes" {
			return errors.New("harness.plugins requires OpenClaw or Hermes")
		}
		seenPlugins := make(map[string]bool, len(h.Plugins))
		for _, plugin := range h.Plugins {
			if !core.ValidPluginName(plugin.Name) {
				return fmt.Errorf("harness.plugins: %q is not an Agent Plugins name", plugin.Name)
			}
			if seenPlugins[plugin.Name] {
				return fmt.Errorf("harness.plugins: %q is selected twice", plugin.Name)
			}
			seenPlugins[plugin.Name] = true
			for key, hostVar := range plugin.SecretEnv {
				if !validEnvName(key) {
					return fmt.Errorf("harness.plugins %q: secret_env key %q is not an environment variable name", plugin.Name, key)
				}
				// The value is not printed: it may be a pasted secret rather than a variable name.
				if !validEnvName(hostVar) {
					return fmt.Errorf("harness.plugins %q: secret_env %q must name a host environment variable", plugin.Name, key)
				}
				if key == "PLUGIN_ROOT" || key == "PLUGIN_DATA" {
					return fmt.Errorf("harness.plugins %q: secret_env must not set %s", plugin.Name, key)
				}
				// PATH is not a credential: it belongs in the server's env in
				// mcp.json, which is read and hashed with the package.
				if key == "PATH" {
					return fmt.Errorf("harness.plugins %q: secret_env must not set PATH; set it in the server's env in mcp.json", plugin.Name)
				}
			}
		}
	}
	if h.Mode != "voice-frontend" && h.VoiceFrontend != nil {
		return errors.New("harness.voice_frontend must be empty unless harness.mode is voice-frontend")
	}
	switch h.Mode {
	case "voice-frontend":
		switch h.Type {
		case "hermes", "openclaw", "codex":
			// Each starts its agent as the frontend's ACP backend; a harness
			// constructor refuses the mode until it implements it.
		default:
			return errors.New("harness.mode voice-frontend requires Hermes, OpenClaw, or Codex")
		}
		if h.Realtime != (HarnessRealtimeConfig{}) || h.VoiceTranscribe != (HarnessVoiceTranscribeConfig{}) {
			return errors.New("harness.realtime and harness.voice_transcribe must be empty in voice-frontend mode")
		}
		if h.VoiceFrontend == nil {
			return errors.New("harness.mode voice-frontend requires harness.voice_frontend")
		}
		if h.Deployment.Backend != "" && h.Deployment.Backend != "docker" {
			return errors.New("harness.mode voice-frontend runs only on the Docker deployment backend")
		}
		return h.VoiceFrontend.validate()
	case "agent":
		if h.Realtime != (HarnessRealtimeConfig{}) {
			return errors.New("harness.realtime must be empty unless harness.mode is realtime")
		}
		if h.VoiceTranscribe != (HarnessVoiceTranscribeConfig{}) {
			return errors.New("harness.voice_transcribe must be empty unless harness.mode is voice-transcribe")
		}
		return nil
	case "realtime":
		if h.Type != "openclaw" {
			return errors.New("harness.mode realtime requires OpenClaw")
		}
		if h.VoiceTranscribe != (HarnessVoiceTranscribeConfig{}) {
			return errors.New("harness.voice_transcribe must be empty unless harness.mode is voice-transcribe")
		}
		return h.Realtime.validate()
	case "voice-transcribe":
		switch h.Type {
		case "openclaw":
			if h.Realtime != (HarnessRealtimeConfig{}) {
				return errors.New("harness.realtime must be empty unless harness.mode is realtime")
			}
			return h.VoiceTranscribe.validateOpenClaw()
		case "hermes":
			if h.Realtime != (HarnessRealtimeConfig{}) {
				return errors.New("harness.realtime must be empty unless harness.mode is realtime")
			}
			if err := h.VoiceTranscribe.TTS.validateNamed("harness.voice_transcribe.tts"); err != nil {
				return err
			}
			if err := h.VoiceTranscribe.STT.validate(); err != nil {
				return err
			}
			return nil
		default:
			return errors.New("harness.mode voice-transcribe requires OpenClaw or Hermes")
		}
	default:
		return errors.New("harness.mode must be agent, realtime, voice-transcribe, or voice-frontend")
	}
}

func (realtime *HarnessRealtimeConfig) validate() error {
	return realtime.validateNamed("harness.realtime")
}

func (realtime *HarnessRealtimeConfig) validateNamed(name string) error {
	if err := realtime.TTS.validateNamed(name + ".tts"); err != nil {
		return err
	}
	if realtime.TrailingSilenceMillis < 0 {
		return fmt.Errorf("%s.trailing_silence_ms must not be negative", name)
	}
	var err error
	if realtime.ChunkDuration, err = parseOptionalPositiveDuration(name+".chunk_duration", realtime.ChunkDurationText); err != nil {
		return err
	}
	if realtime.ListenDuration, err = parseOptionalPositiveDuration(name+".listen_duration", realtime.ListenDurationText); err != nil {
		return err
	}
	if realtime.QuietDuration, err = parseOptionalPositiveDuration(name+".quiet_duration", realtime.QuietDurationText); err != nil {
		return err
	}
	if realtime.AgentWaitDuration, err = parseOptionalPositiveDuration(name+".agent_wait_duration", realtime.AgentWaitDurationText); err != nil {
		return err
	}
	if realtime.ToolCallTimeout, err = parseOptionalPositiveDuration(name+".tool_call_timeout", realtime.ToolCallTimeoutText); err != nil {
		return err
	}
	return nil
}

func (tts *RealtimeTTSConfig) validate() error {
	return tts.validateNamed("harness.realtime.tts")
}

func (voice *HarnessVoiceTranscribeConfig) validateOpenClaw() error {
	if voice.STT != (VoiceSTTConfig{}) {
		return errors.New("harness.voice_transcribe.stt must be empty for OpenClaw voice-transcribe")
	}
	return voice.HarnessRealtimeConfig.validateNamed("harness.voice_transcribe")
}

func (tts *RealtimeTTSConfig) validateNamed(name string) error {
	if tts.Provider == "" {
		tts.Provider = "openai"
	}
	if tts.Provider != "openai" {
		return fmt.Errorf("%s.provider must be openai", name)
	}
	if tts.APIKeyEnv == "" {
		tts.APIKeyEnv = "OPENAI_API_KEY"
	}
	if !validEnvName(tts.APIKeyEnv) {
		return fmt.Errorf("%s.api_key_env must be an environment variable name", name)
	}
	if strings.ContainsRune(tts.BaseURL, 0) || strings.ContainsRune(tts.Model, 0) || strings.ContainsRune(tts.Voice, 0) || strings.ContainsRune(tts.Instructions, 0) {
		return fmt.Errorf("%s contains an invalid NUL byte", name)
	}
	if tts.Speed != nil && (*tts.Speed < 0.25 || *tts.Speed > 4 || math.IsNaN(*tts.Speed) || math.IsInf(*tts.Speed, 0)) {
		return fmt.Errorf("%s.speed must be between 0.25 and 4", name)
	}
	var err error
	tts.Timeout, err = parseOptionalPositiveDuration(name+".timeout", tts.TimeoutText)
	return err
}

func parseOptionalPositiveDuration(name, value string) (time.Duration, error) {
	if strings.TrimSpace(value) == "" {
		return 0, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s must be a positive Go duration", name)
	}
	return duration, nil
}

func (c *RuntimeConfig) validate() error {
	switch c.Backend {
	case "deepseek", "openai":
		if c.Mode != "external" {
			return fmt.Errorf("runtime.backend %s requires external mode", c.Backend)
		}
		if c.Config.File != "" || c.Config.Executable != "" || c.Config.StartupTimeoutText != "" || c.Config.StopTimeoutText != "" || len(c.Config.GPUIndices) != 0 {
			return fmt.Errorf("external %s runtime.config must be empty", c.Backend)
		}
		return nil
	case "sglang":
	default:
		return errors.New("runtime.backend must be deepseek, sglang, or openai")
	}
	switch c.Mode {
	case "external":
		if c.Config.Executable != "" || c.Config.StartupTimeoutText != "" || c.Config.StopTimeoutText != "" || len(c.Config.GPUIndices) != 0 {
			return errors.New("external SGLang runtime.config must not set executable, timeouts, or gpu_indices")
		}
		return nil
	case "managed":
		if strings.TrimSpace(c.Config.File) == "" {
			return errors.New("managed SGLang runtime.config.file is required")
		}
		if strings.TrimSpace(c.Config.Executable) == "" || strings.ContainsRune(c.Config.Executable, 0) {
			return errors.New("managed SGLang runtime.config.executable is required")
		}
		seenGPU := make(map[int]struct{}, len(c.Config.GPUIndices))
		for _, index := range c.Config.GPUIndices {
			if index < 0 {
				return errors.New("managed SGLang runtime.config.gpu_indices must contain only non-negative indices")
			}
			if _, exists := seenGPU[index]; exists {
				return errors.New("managed SGLang runtime.config.gpu_indices must not contain duplicates")
			}
			seenGPU[index] = struct{}{}
		}
		var err error
		c.Config.StartupTimeout, err = time.ParseDuration(c.Config.StartupTimeoutText)
		if err != nil || c.Config.StartupTimeout <= 0 {
			return errors.New("managed SGLang runtime.config.startup_timeout must be a positive Go duration")
		}
		c.Config.StopTimeout, err = time.ParseDuration(c.Config.StopTimeoutText)
		if err != nil || c.Config.StopTimeout <= 0 {
			return errors.New("managed SGLang runtime.config.stop_timeout must be a positive Go duration")
		}
		return nil
	default:
		return errors.New("runtime.mode must be external or managed")
	}
}

// normalizeV1BaseURL accepts the base URL of an OpenAI-compatible server: an
// absolute HTTP(S) URL whose path is exactly the versioned /v1 prefix.
func normalizeV1BaseURL(baseURL string) (string, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" || parsed.Opaque != "" || parsed.User != nil || parsed.RawPath != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.Contains(baseURL, "#") {
		return "", errors.New("must be an absolute HTTP(S) URL without credentials, escaped path, query, or fragment")
	}
	if parsed.Path != "/v1" && parsed.Path != "/v1/" {
		return "", errors.New("path must be exactly /v1")
	}
	parsed.Path = "/v1"
	return parsed.String(), nil
}

func validateExperimentName(name string) error {
	if len(name) > 80 {
		return errors.New("name must not exceed 80 bytes")
	}
	for index, character := range name {
		allowed := character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' || character == '-' || character == '_' || character == '.'
		if !allowed || index == 0 && (character == '-' || character == '.') {
			return errors.New("name must contain only ASCII letters, digits, dashes, underscores, or dots and must not begin with a dash or dot")
		}
	}
	return nil
}

func (stt *VoiceSTTConfig) validate() error {
	if stt.Provider == "" {
		stt.Provider = "openai"
	}
	if stt.Provider != "openai" && stt.Provider != "local" {
		return errors.New("harness.voice_transcribe.stt.provider must be openai or local")
	}
	if stt.Provider == "openai" && stt.Model == "" {
		stt.Model = "gpt-4o-mini-transcribe"
	}
	if stt.Provider == "local" && stt.Model == "" {
		stt.Model = "base"
	}
	if strings.ContainsRune(stt.Provider, 0) || strings.ContainsRune(stt.Model, 0) || strings.ContainsRune(stt.Language, 0) {
		return errors.New("harness.voice_transcribe.stt contains an invalid NUL byte")
	}
	var err error
	stt.Timeout, err = parseOptionalPositiveDuration("harness.voice_transcribe.stt.timeout", stt.TimeoutText)
	return err
}

func (c Versions) validate() error {
	if c.Bridge.Image != "" {
		if err := containerimage.ValidatePinnedTagOnly(c.Bridge.Image); err != nil {
			return fmt.Errorf("bridge.image: %w", err)
		}
	}
	if c.Bridge.BaseImage != "" {
		if err := containerimage.ValidatePinnedTagOnly(c.Bridge.BaseImage); err != nil {
			return fmt.Errorf("bridge.base_image: %w", err)
		}
	}
	if c.Bridge.KubernetesBaseImage != "" {
		if err := containerimage.ValidatePinnedTagOnly(c.Bridge.KubernetesBaseImage); err != nil {
			return fmt.Errorf("bridge.kubernetes_base_image: %w", err)
		}
	}
	if strings.TrimSpace(c.OpenClaw.Image) == "" {
		return errors.New("openclaw.image is required")
	}
	if err := validateRepositoryPin("terminalbench2", c.TerminalBench2.RepositoryURL, c.TerminalBench2.Revision); err != nil {
		return err
	}
	if err := validateRepositoryPin("deepresearchbench", c.DeepResearchBench.RepositoryURL, c.DeepResearchBench.Revision); err != nil {
		return err
	}
	if err := validateRepositoryPin("sweatlasqa", c.SWEAtlas.RepositoryURL, c.SWEAtlas.Revision); err != nil {
		return err
	}
	if err := validateRepositoryPin("swebenchpro.dataset", c.SWEbenchPro.DatasetRepositoryURL, c.SWEbenchPro.DatasetRevision); err != nil {
		return err
	}
	if err := validateRepositoryPin("swebenchpro.evaluator", c.SWEbenchPro.EvaluatorRepositoryURL, c.SWEbenchPro.EvaluatorRevision); err != nil {
		return err
	}
	if c.Toolathlon != (ToolathlonVersions{}) {
		if err := validateRepositoryPin("toolathlon", c.Toolathlon.RepositoryURL, c.Toolathlon.Revision); err != nil {
			return err
		}
	}
	if c.FDBv3 != (FDBv3Versions{}) {
		if err := c.FDBv3.validate(); err != nil {
			return err
		}
	}
	if err := containerimage.ValidatePinnedTagOnly(c.OpenClaw.Image); err != nil {
		return fmt.Errorf("openclaw.image: %w", err)
	}
	// A catalog predating a given harness stays valid: only the image the
	// selected harness actually needs is required, and that is enforced by
	// HarnessImage once the profile's harness type is known. Any image that is
	// present must still be pinned.
	if strings.TrimSpace(c.Hermes.Image) != "" {
		if err := containerimage.ValidatePinnedTagOnly(c.Hermes.Image); err != nil {
			return fmt.Errorf("hermes.image: %w", err)
		}
	}
	if c.DSH.Image != "" {
		if err := containerimage.ValidatePinnedTagOnly(c.DSH.Image); err != nil {
			return fmt.Errorf("dsh.image: %w", err)
		}
	}
	if plugin := c.Hermes.OTelPlugin; plugin != (HermesOTelPluginVersions{}) {
		if err := validateRepositoryPin("hermes.otel_plugin", plugin.RepositoryURL, plugin.Revision); err != nil {
			return err
		}
		if !validPluginVersion(plugin.Version) {
			return errors.New("hermes.otel_plugin.version must be a dotted release number")
		}
	}
	if c.Hermes.GRPCIO != "" && !validPluginVersion(c.Hermes.GRPCIO) {
		return errors.New("hermes.grpcio must be a dotted release number")
	}
	if c.Codex != (CodexVersions{}) {
		if err := c.Codex.validate(); err != nil {
			return err
		}
	}
	for name, plugin := range c.Plugins {
		if err := plugin.validate("plugins." + name); err != nil {
			return err
		}
		if !core.ValidPluginName(name) {
			return fmt.Errorf("plugins.%s: name must be an Agent Plugins name (lowercase letters, digits, hyphens or periods)", name)
		}
	}
	return nil
}

var codexVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func (c CodexVersions) validate() error {
	if err := containerimage.ValidatePinnedTagOnly(c.Image); err != nil {
		return fmt.Errorf("codex.image: %w", err)
	}
	if !codexVersionPattern.MatchString(c.Version) {
		return errors.New("codex.version must be a pinned release in X.Y.Z form")
	}
	for field, value := range map[string]string{"codex.node": c.Node, "codex.codex_acp": c.CodexACP} {
		if value != "" && !codexVersionPattern.MatchString(value) {
			return fmt.Errorf("%s must be a pinned release in X.Y.Z form", field)
		}
	}
	for field, value := range map[string]string{"codex.node_sha256.amd64": c.NodeSHA256.AMD64, "codex.node_sha256.arm64": c.NodeSHA256.ARM64} {
		if value != "" && !codexSHA256Pattern.MatchString(value) {
			return fmt.Errorf("%s must be a lowercase hex SHA-256 digest", field)
		}
	}
	return nil
}

// validate requires exactly one source: a Git pin or a local path.
func (p PluginVersions) validate(name string) error {
	git := p.RepositoryURL != "" || p.Revision != ""
	switch {
	case git && p.Path != "":
		return fmt.Errorf("%s: set repository_url and revision, or path, not both", name)
	case git:
		if err := validateRepositoryPin(name, p.RepositoryURL, p.Revision); err != nil {
			return err
		}
		if p.Subdirectory != "" && !cleanRelativePath(p.Subdirectory) {
			return fmt.Errorf("%s.subdirectory must be a clean relative path inside the repository", name)
		}
	case p.Path != "":
		if p.Subdirectory != "" {
			return fmt.Errorf("%s.subdirectory applies only to a repository", name)
		}
		if filepath.Clean(p.Path) != p.Path || strings.ContainsFunc(p.Path, unicode.IsControl) {
			return fmt.Errorf("%s.path must be a clean path", name)
		}
	default:
		return fmt.Errorf("%s: set repository_url and revision, or path", name)
	}
	return nil
}

func cleanRelativePath(value string) bool {
	return !filepath.IsAbs(value) && filepath.Clean(value) == value && value != "." && value != ".." &&
		!strings.HasPrefix(value, "../") && !strings.ContainsFunc(value, unicode.IsControl)
}

var codexSHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validPluginVersion(version string) bool {
	parts := strings.Split(version, ".")
	for _, part := range parts {
		if part == "" || strings.Trim(part, "0123456789") != "" {
			return false
		}
	}
	return len(parts) >= 2
}

// HarnessImage returns the pinned image the named harness runs from. The set of
// harnesses is enumerated rather than discovered, so an unknown type is an
// error instead of an empty result.
func (c Versions) HarnessImage(harnessType string) (string, error) {
	var image, field string
	switch harnessType {
	case "openclaw":
		image, field = c.OpenClaw.Image, "openclaw.image"
	case "hermes":
		image, field = c.Hermes.Image, "hermes.image"
	case "codex":
		if err := c.Codex.validate(); err != nil {
			return "", err
		}
		image, field = c.Codex.Image, "codex.image"
	case "dsh":
		image, field = c.DSH.Image, "dsh.image"
		if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?$`).MatchString(c.DSH.Version) {
			return "", errors.New("dsh.version must name an explicit published release")
		}
	default:
		return "", fmt.Errorf("unsupported harness type %q", harnessType)
	}
	if strings.TrimSpace(image) == "" {
		return "", fmt.Errorf("%s is required for harness type %q", field, harnessType)
	}
	return image, nil
}

// validHostName accepts a bare IP literal, IPv6 included, or a DNS name
// judged label by label -- the same rule as the adapter's own validator,
// since the value reaches the sandbox's forwarder unchanged.
func validHostName(value string) bool {
	if net.ParseIP(value) != nil {
		return true
	}
	if value == "" || len(value) > 253 {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if !validHostLabel(label) {
			return false
		}
	}
	return true
}

// validHostLabel is one DNS label: 1-63 letters, digits or hyphens, not
// starting or ending in a hyphen.
func validHostLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for _, character := range label {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '-' {
			continue
		}
		return false
	}
	return true
}

func validateRepositoryPin(name, repositoryURL, revision string) error {
	if strings.TrimSpace(repositoryURL) == "" {
		return fmt.Errorf("%s.repository_url is required", name)
	}
	if strings.TrimSpace(revision) == "" {
		return fmt.Errorf("%s.revision is required", name)
	}
	repository, err := url.Parse(repositoryURL)
	if err != nil || repository.Scheme != "https" || repository.Host == "" {
		return fmt.Errorf("%s.repository_url must be an absolute HTTPS URL", name)
	}
	if repository.User != nil || repository.RawQuery != "" || repository.Fragment != "" {
		return fmt.Errorf("%s.repository_url must not contain credentials, a query, or a fragment", name)
	}
	if !isHex(revision, 40) {
		return fmt.Errorf("%s.revision must be a 40-character Git revision", name)
	}
	return nil
}

func isHex(value string, characters int) bool {
	if len(value) != characters {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validEnvName(value string) bool {
	for i, r := range value {
		if r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return value != ""
}
