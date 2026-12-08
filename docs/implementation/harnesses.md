# Harness implementations

These mechanisms implement the [AgentHarness contract](../design/harness.md).
Supported modes and image pins are listed in [supported components](../supported.md);
voice setup remains in the [voice guide](../voice_mode.md).

## OpenClaw Gateway and voice

OpenClaw container lifecycle, gateway protocol, and voice-session semantics are
separate concrete responsibilities. `openclaw.Manager` composes the shared
`harness.Runtime` and requests one private service endpoint through deployment. The Docker implementation publishes an
ephemeral host-loopback port. `openclaw/gateway.Client` owns one
authenticated WebSocket protocol connection and bounded fail-closed frame
dispatch. `openclaw/realtime.Runner` consumes that client for talk/chat/tool
session semantics; the gateway package intentionally contains no voice event
parsers or Docker lifecycle.

The transport uses Gorilla WebSocket for connection and frame handling, including
legal fragmented messages and interleaved control frames. The 64 MiB limit applies
to the assembled message; cancellation closes the connection. Gateway request
correlation and ambiguous-admission handling remain in the existing client.

Text, realtime and voice-transcribe modes share the authenticated Gateway transport. Text sends exactly one pinned-version `agent` request and correlates accepted and terminal responses by both frame request ID and non-empty run ID; an ambiguous send, disconnect, timeout, or protocol mismatch is never retried. Realtime and voice-transcribe require read and write scopes, while text requires write scope. Only sanitized role and
sorted scope metadata may leave the authentication boundary.

Realtime and voice-transcribe both convert the task instruction to staged audio and stream it through an authenticated OpenClaw Gateway Talk session. Realtime owns one `realtime` talk session and may invoke nested agent runs through the same authenticated client. Voice-transcribe owns one `transcription` session only for streaming speech recognition. After the final transcript is accepted, ARIES closes that realtime gateway connection and opens a response-only gateway connection with agent write scope for an OpenClaw agent request using the transcript as text input. Their audio, transcript, result, and optional event records remain private harness artifacts. The separate realtime/TTS credential is staged privately for voice mode and is not part of model configuration, Gateway authentication, or structured results.

OpenClaw retains selected session archive files under `telemetry/`, redacting
credentials. Files keep their basenames; a numeric prefix disambiguates collisions
so distinct entries are retained.

Its native SSH sandbox receives the resolved per-sandbox listener endpoint on
the shared bridge service. Because the pinned image has no `ssh` executable,
ARIES stages `aries-ssh-client` and configures OpenClaw to use it. SSH requires
no client identity or password. OpenClaw emits `StrictHostKeyChecking no`,
`UpdateHostKeys no`, and `UserKnownHostsFile /dev/null`; no SSH key or
known-hosts file is staged. Model and Gateway credentials retain their separate
native roles.

### OpenClaw voice-frontend

`harness.mode: "voice-frontend"` runs an image preparation derives from the
pinned OpenClaw image with the `qwen_audio_agent` release installed globally
(`aries-local/openclaw-voicefrontend`); the user stays `node`, so nothing runs
as root. The container environment and `openclaw.json` are the text route's.
`/run/aries/frontend-launcher` starts `openclaw gateway run` on loopback port
18790 through the usual launch script, waits for its `/readyz` (the frontend's
bridge fails at once against a Gateway that is not listening), then exports the
frontend's settings and runs the qwen-audio Gateway on 3101, so OpenClaw never
inherits them.

The backend settings point the Gateway at that OpenClaw Gateway as an external
backend: `OPENCLAW_BASE_URL=http://127.0.0.1:18790`,
`QWEN_AUDIO_AGENT_BACKEND_OWNERSHIP=external`, `OPENCLAW_ACP_BIN` (a wrapper
running `node /app/openclaw.mjs ... --no-prefix-cwd` with absolute paths, which
also drops the bridge's `[Working directory: ...]` line, a meaningless runtime
path), `OPENCLAW_GATEWAY_TOKEN_FILE` (a 0600 copy of the per-task Gateway token
in the bridge's own state directory), and a staged workspace. The permission
mode is `native`, because the Gateway refuses `full` for OpenClaw; sandboxed
exec needs no approval under ARIES's configuration, and the simulated user
grants any remaining request for the Task. Readiness checks OpenClaw's
`/readyz`, then `/api/health` with backend `READY`. ACP sessions are
`agent:main:acp-bridge:*` in ARIES's Gateway, so session telemetry is collected
as in text mode. `frontend-direct` starts no OpenClaw Gateway.

## Hermes

Hermes is the second supported harness. It runs the ARIES Hermes image, built
from the pinned upstream image with `hermes-otel`, the ARIES Hermes plugin,
the Hermes seam patch, and the gRPC Python runtime. The same image serves
`hermes-ssh` and `hermes-grpc`. It supports text and voice-transcribe modes;
`harness.mode: "realtime"` remains OpenClaw's.

`hermes.Manager` starts one foreground native Gateway per task occurrence using
`hermes gateway run --no-supervise --external-supervisor`. The launcher exports
privately staged credentials; the API credential is separate from the model key.
The deployment supplies a private service address. Readiness requires an
authenticated `/v1/models` response.

`hermes/gateway.Client` submits the exact instruction as JSON to `POST /v1/runs`
with a unique task session ID, then polls `GET /v1/runs/{id}`. Native completion,
failure, and interruption remain distinct from transport failure. Admission is
never retried after an ambiguous response. Cancellation requests
`POST /v1/runs/{id}/stop`; only confirmed runtime removal followed by bridge
revocation permits evaluation. An HTTP disconnect or a `stopping` response is
not proof of termination.

Voice-transcribe preserves whole-recording transcription through the configured
Hermes ASR provider. Its transcript then follows the same native Gateway run
path as a text instruction. It does not stream audio through the Hermes API.

Final text comes from the native run's `output`; the trajectory remains Hermes's
SQLite session export. `session-outcome.json` records the native run/session IDs,
terminal state, and submission-to-observation timing. See the
[artifact guide](../run-results.md) for the migration mapping.

### Pinned Gateway compatibility

The inspected `v2026.8.31` tag resolves to source commit
`29112bef099274229cadff79cdff7bf7b99c4b77`. Its
[run API](https://github.com/NousResearch/hermes-agent/blob/29112bef099274229cadff79cdff7bf7b99c4b77/gateway/platforms/api_server_runs.py)
and [agent construction](https://github.com/NousResearch/hermes-agent/blob/29112bef099274229cadff79cdff7bf7b99c4b77/gateway/platforms/api_server.py)
define the request and completion behavior used here.

The Gateway reads `platform_toolsets.api_server`; the old CLI toolset key is no
longer used. `HERMES_YOLO_MODE=true` supplies the former `--yolo` approval policy
before the Gateway imports its tools. The native API does not expose the CLI's
`--ignore-rules` behavior. Native memory, user-profile, background-review, and curator defaults are
preserved. These may add task-local state or model work that historical CLI runs
with `--ignore-rules` omitted; they are not disabled to emulate the CLI. Each task has a fresh private Hermes home and workspace.
The Gateway seeds its default `SOUL.md`, whose identity text matches the old
CLI fallback in this pin. Its API constructor does not forward the general
Gateway context-file suppression setting. Context discovery reads local harness
files, not sandbox files through the bridge. ARIES starts in a private workspace; if a
sandbox workdir also exists in the harness image, native discovery can consult
that local path. This remaining difference matters when comparing historical
CLI runs with unusual workdirs.
Bundled skills are synchronized by Gateway startup; the API toolset allowlist
remains explicit, including delegation only when enabled. No CLI fallback is retained.

On SSH runs, Hermes reads its SSH target from environment variables, so ARIES sets
`TERMINAL_ENV=ssh` with the bridge's resolved host, port, and user.
`TERMINAL_SSH_KEY` is omitted; native OpenSSH connects without client credentials.
Hermes keeps its own ControlMaster reuse and `StrictHostKeyChecking=accept-new`
behavior. Every listener in the run shares the bridge service's host key.
The default working directory is the sandbox workdir the bridge reports on its
endpoint. Individual terminal calls may select another workdir. Hermes prefixes each command with
`builtin cd -- <dir> || exit 126`, so ARIES names that directory both in
`TERMINAL_CWD` and in a `terminal:` section of the rendered configuration
(backend, directory, timeout). `HERMES_HOME`
is relocated to a staged private directory so the image's declared `/opt/data`
volume holds no run state; that one anonymous volume is still created by Docker
and is the only mount the harness tolerates. The model credential is written to
the rendered configuration as a `${NAME}` reference, staged separately as a
private key file, and exported by the launcher inside the container, so no
credential value reaches the configuration, Docker metadata, or results.

Four upstream details are load-bearing. First, `/opt/hermes/bin/hermes` sits
earliest on `PATH` and is a privilege-drop shim: invoked as root it re-execs the
real binary as the image's unprivileged `hermes` user. Everything ARIES stages
is therefore owned by that user, asserted by the container's own start command
because the Engine's copy API resets archive ownership to root. Staging as root
instead leaves the agent unable to read its own configuration, and the failure
surfaces far from its cause. Authenticated Gateway readiness confirms the service can start with the staged
configuration.

Second, Hermes requires `/bin/bash` in the task image, because every tool call
it issues is `bash -c` on the remote.

Third, Hermes accepts only provider names in its own registry, and rejects unknown provider names. The pinned version does not know
`sglang` or a plain `openai` provider, so the renderer maps both backends to
Hermes's generic `custom` provider, which routes to `model.base_url`, in the
rendered config. DeepSeek is a
built-in provider and stays as written.

Hermes configuration uses the repository's YAML encoder. Optional native fields
stay omitted unless configured; explicit zero temperature remains present.
Opaque request-body numbers retain their precision, and placeholders remain
strings until native expansion.

Fourth, three optional profile blocks render into `config.yaml` only when set:
`model.context_length` / `max_tokens` / `temperature`, `harness.compaction`,
and `harness.hermes.extra_body`. Compaction is a general harness capability and
stays on the shared `harness` block; `extra_body` is a Hermes escape hatch, so
it lives under the type-specific `harness.hermes` block. It is a non-empty JSON
object written as the `extra_body` of one `custom_providers` entry, which
Hermes merges into every chat request for its `custom` provider. Explicit
`model.temperature`, including zero, uses this same request path on `sglang`
and `openai`; temperature is carried explicitly in the custom request body.
Native DeepSeek temperature and duplicate temperature settings in the profile
and extra body are rejected. Hermes expands
`${NAME}` references in its configuration from the process environment, so the
harness exports `ARIES_RUN_ID` and `ARIES_TASK_ID` into the container and a
profile can tag every request with the task; a profile may reference only those
two, which keeps the credential reference out of request bodies. The profile
loader also rejects any field, at any depth, named like a credential, so a
literal key cannot reach the retained `config.yaml` or the request bodies. The `v2026.8.31` image also sets
`HERMES_WRITE_SAFE_ROOT=/opt/data`, which makes `write_file` and `patch` refuse
every sandbox path; the harness clears it, because the sandbox is the isolation
boundary and the tools act on it through the bridge.

Every run enables the `hermes_otel` plugin. For Docker, preparation builds
the ARIES Hermes image from the pinned upstream image after it pulls images.
For Kubernetes, [image publishing](../../k8s/README.md#3-publish-the-images-the-cluster-pulls)
builds and pushes the same recipe before the run. Kubernetes preparation
requires that published image and does not build it. The
[image recipe](../../pkg/harness/hermes/image.go) adds the pinned
`hermes-otel` plugin, `grpcio`, the ARIES Hermes plugin, and the Hermes seam
patch. `configs/versions.json` pins the upstream image,
`hermes.otel_plugin` (repository, release, and revision), and
`hermes.grpcio`. The local tag contains the `hermes-otel` and `grpcio`
versions and a hash of the base reference, both pins, the recipe, and all
build context files. For Docker, a change to any of these inputs builds a new
image; otherwise ARIES reuses the cached image. The recipe installs
`hermes-otel` in the Hermes virtual environment and copies it into Hermes's
bundled plugin directory (`/opt/hermes/plugins/hermes_otel`). ARIES
relocates `HERMES_HOME` per task, and Hermes does not scan that plugin's
entry-point group. The recipe also installs `grpcio` in the same
environment, copies the ARIES Hermes plugin into `/opt/hermes/plugins/aries`,
and applies `seam.py` at image build time.
The first build fails if the base image has Hermes older than 0.21 or if the
seam anchors are absent. No OTLP backend is configured, so `hermes-otel`
makes no network calls. It keeps spans in SQLite under `HERMES_HOME`, with
content capture off. After the Gateway request finishes, before container
removal, a fixed-argv `python3` exec
dumps them to `telemetry/otel-spans.jsonl`. A missing or empty store is not a
failure; a dump that would exceed the exec output bound keeps the spans that
fit, in end order, and logs a warning; any other dump failure fails the run,
like other artifact collection failures.
Each span carries the wall-clock start and end of one tool call, model call, or
API request, which Hermes's session export does not record. On `hermes-ssh`,
Hermes passes no trace context to the bridge, so execs are attributed to a tool
call by time only (the bridge record's `started_at` is the exec's start and its
`timestamp` is the exec's end), and background work is not linked. On
`hermes-grpc`, the plugin passes the id of the running tool call to the bridge,
so each record names its tool call in `tool_call_id`. Two kinds of sandbox
calls have no id: the polls of a background process, and the tools that
`execute_code` runs.

### Hermes over gRPC

With `bridge.type: "hermes-grpc"`, Hermes runs its terminal and file tools
through the [gRPC transport](grpc-bridge.md). The ARIES Hermes image already
contains the plugin, its Python gRPC runtime, and the patched Hermes file-tool
seam. No plugin files or executable are staged for each task.

The rendered `config.yaml` sets `terminal.backend: "aries"`, adds `aries` to
`plugins.enabled` after `hermes_otel`, and sets the resolved bridge address
at `plugins.entries.aries.settings.grpc_target`. The Gateway takes the backend
from `config.yaml` before `TERMINAL_ENV`. The environment also sets
`TERMINAL_ENV=aries`, because some Hermes paths read that variable directly.
It sets no `TERMINAL_SSH_*` values. The workdir, `TERMINAL_CWD`, and timeout
rules are the same as on SSH.

The [plugin](../../pkg/harness/hermes/plugin/__init__.py) registers the `aries`
terminal backend. It is available only when `grpcio` is installed and
`grpc_target` is set. The plugin reads the running tool-call id from the
Hermes context variable and sends it as `aries-tool-call-id` metadata on each
call. There is no id outside a tool call. The plugin fails to load if the
pinned Hermes does not have that variable. Each command uses one unary `Exec`
call through a channel shared by the environment's command and file tools.
Cancellation cancels that call. The backend creates no
`FileSyncManager`, so Hermes syncs nothing into the sandbox, and there is no
`~/.hermes` sync for the bridge to refuse. Its file operations send reads, the
small probes (binary sample, byte order mark, line ending), and the atomic
write through the typed file procedures. Hermes's own tool logic above them
does not change. Search, patch reads, delete, move, similar-name suggestions,
the UTF-16 fallback, and the `write_file` digest check and lint still run as
shell commands through `Exec`. A bridge failure is a tool error, never a
silent fallback to the shell. A typed file call that does not end in three
times the Hermes terminal timeout (540 s with the default 180 s) is also a
tool error.

The pinned Hermes creates `ShellFileOperations` for every backend, so a backend
cannot supply typed file operations. The [seam script](../../pkg/harness/hermes/seam.py)
adds `BaseEnvironment.get_file_operations()`, which gives `None` by default, to
`tools/environments/base.py`. It also makes `tools/file_tools.py` ask the
environment first. The anchors of these edits are tied to the pinned
`v2026.8.31` source. The script checks every anchor before it writes, and a
missing anchor fails the image build. A second run changes nothing. Remove
the script when the upstream pin carries the seam. The image build applies
the seam once, before any task container starts. The launcher does not patch
Hermes at container start.

The ARIES Hermes image contains these files for both Hermes transports:

| Image path | Purpose |
| --- | --- |
| `/opt/hermes/plugins/aries/plugin.yaml` | Bundled plugin manifest |
| `/opt/hermes/plugins/aries/__init__.py` | In-process gRPC client |
| `/opt/hermes/plugins/aries/sandbox_pb2.py` and `sandbox_pb2_grpc.py` | Generated Python gRPC bindings |
| `/opt/hermes/plugins/hermes_otel/` | Bundled telemetry plugin |

The image also has pinned `grpcio` in `/opt/hermes/.venv` and the seam patch
in the installed Hermes file tools. Hermes loads the bundled ARIES plugin on
SSH runs too, but `terminal.backend: "ssh"` selects native SSH and its
`ShellFileOperations`. The ARIES plugin is unused on these runs.

The task archive stages configuration, credentials, and launcher files, not
the plugin or the seam. OpenClaw runs still stage `aries-ssh-client` from the
endpoint's `ClientSourceFile`; this path is unchanged. The Hermes harness
accepts a gRPC endpoint only for user `aries`, with no client command or client
source file.

### Hermes voice-frontend

`harness.mode: "voice-frontend"` runs qwen-audio-agent's Gateway instead of
`hermes gateway` in the harness runtime, from an image preparation derives from
the ARIES Hermes image (`aries-local/hermes-voicefrontend`). The base already
ships Node and npm; the recipe installs the `qwen_audio_agent` release
and applies `acp_seam.py`, which, like `seam.py`, checks every anchor and fails
the build on a moved pin. The seam makes the pinned ACP adapter advertise HTTP
and SSE MCP support, which the Gateway requires of a backend, and makes ACP
sessions resolve `platform_toolsets.api_server` and `agent.disabled_toolsets`
as the gateway route does, instead of the fixed `hermes-acp` toolset (web,
browser, memory, delegation). It also keeps an explicitly empty toolset list
empty when the Gateway registers its coordination MCP server (the pinned
adapter would fall back to `hermes-acp`), and gives ACP agents the
`agent.max_turns` budget the gateway route resolves (the pinned adapter leaves
it unlimited). Without it, no-sandbox-tools tasks, disabled subagents, disabled
web search and the turn limit would not hold under ACP.

The Gateway passes its ACP child only system and `HERMES_*` variables, so the
mode cannot rely on the environment the gateway route uses:

- The SSH target is also rendered in `config.yaml` (`terminal.ssh_host`,
  `ssh_port`, `ssh_user`).
- Every other non-`HERMES_*` runtime setting is rendered into
  `$HERMES_HOME/aries.env`; the launcher copies it to Hermes's own `.env` and
  appends the staged model, extract, and MCP secrets in single quotes, so
  secrets never appear in rendered files. Secrets with quotes, line breaks,
  `${`, a doubled backslash or a trailing backslash are refused at `Start`:
  inside single quotes `python-dotenv` still expands `${NAME}`, halves `\\`,
  and lets a final backslash escape the closing quote.
- The Gateway starts Hermes in the task workdir as the unprivileged runtime
  user, which cannot traverse `/root`, so a workdir under `/root` is refused.
- `HERMES_BIN` is absolute, because the Gateway's child PATH lacks
  `/opt/hermes/bin`; `HERMES_WORKSPACE` is the sandbox workdir, which the start
  command creates in the runtime with `mkdir -p` because the Gateway spawns
  Hermes there. ACP names it as the session cwd, which the SSH terminal maps to
  the sandbox.

The start command drops to the `hermes` user with `s6-setuidgid` before
starting Node, so neither the Gateway nor Hermes runs as root. The frontend key
is staged as a 0600 file and exported only to the Gateway. The Gateway's access
token is the per-task Gateway credential; it binds `0.0.0.0:3101` (`--lan`) and
the deployment publishes that port. Readiness waits for `/api/health` and
requires its `backend.code` to be `READY`, since the Gateway answers ready even
when Hermes failed to start; `START_FAILED` fails `Start` at once. The
Gateway's state lives under the staged root (`QWAUDIO_CONFIG_DIR`), never in
the workdir.

In `frontend-direct`, the backend is `none`. A Node relay forwards a loopback
port to each task MCP server, because the frontend's MCP client takes plain
HTTP only on loopback and no SSE, and a discovery script lists each server's
tools over streamable HTTP and writes the frontend's MCP configuration before
the Gateway starts.

`Run` drives the session with the simulated user
(`pkg/harness/qwenaudio/user`) over the Gateway client
(`pkg/harness/qwenaudio/gateway`), then collects the usual Hermes evidence:
ACP sessions share `HERMES_HOME/state.db` with gateway sessions, so the session
export and OTel spans work unchanged. ACP session IDs are chosen by Hermes;
the Gateway keeps one persistent coordinator session per runtime, which is per
task in ARIES. The Gateway sends no Task ID over ACP, so `Run` matches each
`acp.request` span to the Gateway Task whose run window contains its start and
writes the result to `frontend-tasks.json`; the Gateway's own log is in
`container.log`.

## Codex

`codex.Manager` uses the shared harness runtime to stage the unmodified static
CLI `0.157.1` into a separate tag-pinned Linux runtime, checks its reported
version, and invokes one `codex exec --json` turn through deployment execution.
The instruction remains one argv element. The runtime enables
no-new-privileges, as for the other harnesses, and the deployment confirms it
before start. The model provider uses the Responses API; a wrapper reads the credential
from a private file, so it never enters runtime metadata. JSONL trajectory,
stderr, and placeholder-only TOML are private artifacts. After the turn, the
harness copies Codex's native session rollouts out of the still-running runtime
through the deployment archive operation.

The pinned `environments.toml` selects only the bridge-backed environment
(`include_local = false`) and spawns the staged `aries-codex-ssh` helper with
the endpoint address. The helper gives each executor call its own SSH exec, so
shell and filesystem operations use Codex's native executor inside the task
sandbox, one call per bridge record, through the
[Codex SSH bridge](ssh-bridges.md#codex-ssh-bridge). The harness holds an empty
matching workdir for CLI path validation, not a copy of the task repository.
HTTPS endpoints receive the host's validated public CA bundle at the standard
Linux trust path. Task MCP servers render as required native `mcp_servers`
entries, and a task without sandbox tools gets no environment, so Codex offers
no shell, patch, or image tools; see the [Codex guide](../codex.md#task-mcp-servers-and-tasks-without-sandbox-tools).
Sub-agents use Codex's multi-agent V2 with its bundled proactive delegation
text as the mode hint, so the profile's reasoning effort is sent unchanged;
see [sub-agents](../codex.md#sub-agents). See the [Codex guide](../codex.md)
for setup and model requirements.

### Codex voice-frontend

The derived image (`aries-local/codex-voicefrontend`) adds to the pinned Debian
image the official Node tarball, verified by SHA-256, and the pinned
qwen-audio-agent and `codex-acp` releases; the build deletes `codex-acp`'s
bundled Codex and fails if any `codex` is on PATH, so only the staged CLI can
run. The start command drops to uid 65532 with `setpriv` before the launcher,
so the Gateway, `codex-acp`, the App Server, and the SSH helper never run as
root. The backend settings are `CODEX_ACP_BIN`, `CODEX_PATH` (the staged
CLI), `CODEX_WORKSPACE` (the workdir), and `CODEX_HOME`; the Gateway passes its
child only system and `CODEX_*` variables, so the model key is staged as a
0600 `CODEX_HOME/.env`, which Codex loads itself. Permission mode `full` makes
`codex-acp` start sessions in `agent-full-access` (approval never,
danger-full-access), the policy `config.toml` already sets. Readiness checks
the CLI version, then `/api/health` with backend `READY`. Evidence is the
voice-frontend files plus Codex's own rollouts from `CODEX_HOME/sessions`; a
backend run that leaves no rollout fails.

## Model Context Protocol (`MCP`)

ARIES supports configuring Model Context Protocol (`MCP`) servers for agent harnesses via `harness.mcp_servers`.

`core.MCPServerConfig` defines the server configuration (name, command/`args` for `stdio`, or `url` for `SSE`/`HTTP`). A `url` server may name its `transport` (`sse` or `streamable-http`; empty keeps the harness's default, which differs between harnesses) and any server a per-call `timeout_seconds` (zero keeps the harness's default). Configuration validation is enforced by `core.ValidateMCPServer`:

- Server names must not contain `whitespace` or control characters.
- Either an executable command or an absolute `HTTP`/`HTTPS` `url` must be specified, never both.
- Environment variable mappings are split into benign plain text (`env`) and host credentials (`secret_env`):
  - `env` maps target variables to plain text values that do not contain control characters.
  - `secret_env` maps target variables to host environment variable names. Raw secrets are rejected at validation time; rendered configurations persist `${NAME}` placeholders, and harness session startup stages credentials into private key files (`0600`) exported by in-container launcher scripts rather than exposing them in container environment metadata.
  - Both `env` and `secret_env` are supported for command servers and rejected for `url` servers.
- `transport` applies only to `url` servers; `timeout_seconds` must not be negative.

Each harness scrubs the `secret_env` values from everything it saves (session exports, logs, the retained config) together with its own keys. A harness's `RedactEnv` option names further host variables whose values the harness is never given but scrubs the same way: a benchmark's credentials that reach the sandbox, where the agent can read them (the harness wiring fills it from Toolathlon's `credentials_env` and `credential_files_env`). A multi-line or `JSON` value is scrubbed by its lines and string fields as well (`core.SecretParts`).

For a task with `NoSandboxTools`, Hermes leaves `terminal`, `file` and
`code_execution` out of `platform_toolsets` and disables them, and OpenClaw
also denies `exec` and `process`.

Harnesses manage `MCP` execution and network boundaries as follows:

- **Command servers (`stdio`)** execute directly inside the agent container environment.
- **`URL` servers (`HTTP`/`SSE`)** connect over the network to remote endpoints rather than running inside the local container.
- **OpenClaw**: Configures `MCP` servers in the rendered `openclaw.json` under `mcp.servers`. In `sandboxed` execution, `MCP` tool access is gated by appending `"bundle-mcp"` to `tools.sandbox.tools.alsoAllow`.
- **Hermes**: Renders configured `MCP` servers into `config.yaml` under `mcp_servers`, enabling in-container agent discovery and invocation.

A benchmark can also serve MCP servers from inside the sandbox: it declares
them in `core.TaskServices.MCP` (Toolathlon's gateway), the deployment resolves
their addresses for the sandbox's placement into `HarnessConnectivity.MCPServers`,
and each harness puts them ahead of the profile's servers when it starts
(`harness.MCPServers`, which refuses a name used twice).

MCP tools do not automatically pass through the ToolBridge or inherit
task-sandbox isolation.

## Shared mechanics and connectivity

Each manager holds a named `runtime *harness.Runtime`. Its `RuntimeOptions`
contains the shared deployment, image, output directory, timeouts, logger, and
credential lookup. Native managers retain one options value, with shared mode,
web, subagent, and MCP inputs in `Common harness.Options` and native settings
alongside it. Wiring maps the shared fields once; native constructors retain
their own defaults and supported modes. The runtime owns the task occurrence, allocation and private
archive upload, deployment validation/start, rollback, single-instruction
admission, stop coordination, and transport closure. Native readiness remains
separate from starting the process. Ownership and failure guarantees follow the
[harness contract](../design/harness.md#lifecycle-cancellation-and-failure).

`pkg/harness` also provides the credential owner, private archive construction,
artifact bookkeeping, model and URL validation (including a nonempty hostname),
and shared speech-synthesis inputs. Internal private-file helpers share bounded log filtering and random
ID/token generation. Credential error redaction preserves cancellation without
retaining an original error that could expose a secret. A running request takes an independent credential snapshot so concurrent
cleanup cannot erase its redaction inputs. Native managers choose filenames,
permissions, archive ownership, and launch commands; Hermes's runtime user and
image volume handling remain explicit.

Configuration schemas, readiness, Gateway protocols, cancellation, voice
behavior, and trajectory interpretation remain in the concrete packages. Policy
differences remain there too: OpenClaw can fall back when an extraction credential
is missing, while Hermes requires it. Hermes also retains its reserved
`API_SERVER_*` environment-name restriction and native defaults.

Search URLs come from resolved task connectivity. Deep Research Bench declares
its search service; the task environment resolves the URL. Both native renderers
use `harness.ValidateSearch`, including when called independently of a manager.
Connectivity data remains in `pkg/core`; no renderer embeds a sandbox DNS name.
The typed placement handoff is documented in the
[deployment contract](../design/deployment.md#endpoint-handoff).

## Deployment and evidence

Harness and sandbox currently require the same local Docker daemon; see
[Docker topology](docker.md#composition-and-topology). Shared ownership and
shutdown rules are in the [harness contract](../design/harness.md#deployment-and-substitution).

Sources: [OpenClaw manager](../../pkg/harness/openclaw/harness.go),
[Gateway client](../../pkg/harness/openclaw/gateway/client.go),
[agent protocol](../../pkg/harness/openclaw/gateway/agent.go),
[Hermes manager](../../pkg/harness/hermes/harness.go),
[Hermes Gateway client](../../pkg/harness/hermes/gateway/client.go),
[Hermes renderer](../../pkg/harness/hermes/config.go), and
[MCP validation](../../pkg/core/mcp.go).
[OpenClaw tests](../../pkg/harness/openclaw/harness_test.go) and
[Hermes tests](../../pkg/harness/hermes/harness_test.go) cover deployment injection,
partial startup rollback, secret handling, request execution, and positive stop.
These are source references, not a claim of a new runtime validation.
