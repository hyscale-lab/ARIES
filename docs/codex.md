# Codex with a Responses API model server

ARIES supports the unmodified Codex CLI `0.157.1` as a text harness, and
behind a realtime voice frontend in
[`voice-frontend` mode](voice_mode.md#voice-frontend), paired
with `codex-ssh`. This version's experimental native remote executor carries
shell and filesystem tools over SSH into the task container. The harness and
evaluator therefore operate on the same task files, with the usual harness
stop and bridge revocation gates before evaluation.

A particular model is usable only when its serving stack implements the
Responses API and the native tool-call formats expected by this Codex version;
the deterministic integration test implies no live model result.

## Prepare the pinned CLI

Linux, Docker, and the normal ARIES build prerequisites are required. Use the
official static musl binary matching both the host and task-image architecture.
For `linux/amd64`, run from the ARIES repository:

```sh
mkdir -p .cache/codex/0.157.1
curl -fL --retry 3 \
  https://github.com/openai/codex/releases/download/rust-v0.157.1/codex-x86_64-unknown-linux-musl.tar.gz \
  -o .cache/codex/0.157.1/release.tar.gz
printf '%s  %s\n' \
  e98c1e8e028e8137fa2d2415c82ec58e7b3701a627e3554aace5b3ca31454af2 \
  .cache/codex/0.157.1/release.tar.gz | sha256sum -c -
tar -xzf .cache/codex/0.157.1/release.tar.gz -C .cache/codex/0.157.1
mv .cache/codex/0.157.1/codex-x86_64-unknown-linux-musl .cache/codex/0.157.1/codex
make build
```

The checksum above identifies the archive used for validation. ARIES rejects
scripts, dynamic executables, symlinks, and a staged CLI that reports a
different version. `make build` also builds the static `aries-codex-ssh`
client; keep it beside `bin/aries`, and build the bridge image with
`make bridge-image`.
The version and base image are declared in `configs/versions.json`.
For HTTPS endpoints, ARIES stages the host's public X.509 CA bundle into the
pinned harness image at `/etc/ssl/certs/ca-certificates.crt`. The host must have
a regular system CA bundle; invalid, oversized, or symlink inputs fail before
container admission. HTTP endpoints do not require a CA bundle. ARIES does not
install packages into the image or disable TLS verification.

## Configure and run

Edit `profiles/codex-tb2-fix-git-openai.json`:

- Set `model.base_url` to a `/v1` endpoint reachable from the harness container.
  Host-loopback `127.0.0.1` refers to the container itself.
- Set `model.id` to the exact served model ID and export the credential under
  `model.api_key_env` (`MODEL_API_KEY` in the example). For an unauthenticated
  local server, use a non-secret placeholder if the server accepts one.
- Keep `harness.type: "codex"` paired with `bridge.type: "codex-ssh"`. Codex
  runs only on the Docker deployment backend; a Kubernetes profile is rejected.
  `harness.codex.executable` is relative to the profile file. Optionally set
  `model.context_length` to the model's actual window.

Use `runtime.backend: "openai"` for an external server, or `"sglang"` for
the existing SGLang runtime path. Both require streaming `/v1/responses` with
tool calls. Model discovery checks `/v1/models`; it does not test Responses
compatibility. This integration has no Chat Completions translation and
rejects the native DeepSeek backend, `max_tokens`, `temperature`, the
realtime and voice-transcribe modes, web, profile MCP servers, and compaction
settings. `model.reasoning_effort` is sent unchanged
(`off` becomes `none`); Codex's own `ultra` and `persistent` selections are
not accepted.

### Sub-agents

Codex enables native sub-agents by default, so ARIES always renders the
choice. `harness.subagents.enabled` defaults to `true`, as for the other
harnesses; `false` writes `[agents] enabled = false`.

When enabled, ARIES turns on Codex's multi-agent V2 backend and sets its mode
hint to Codex's own bundled proactive delegation text. Codex otherwise
injects that text only under reasoning effort `ultra`, and on models it has no
catalog metadata for, which includes self-hosted servers, `ultra` also
rewrites the requested effort to `medium`. The hint gives the same prompt
while the profile keeps control of the effort. Without it, V2's default mode
tells the model not to delegate unless asked. A unit test keeps the text
byte-identical to the pinned source.

`harness.subagents.max_concurrent` maps to
`agents.max_concurrent_threads_per_session` and counts children. Children
inherit the parent model and use the same bridge-backed environment, so
their tool calls are bridge records like the parent's.

```sh
./bin/aries setup profiles/codex-tb2-fix-git-openai.json
./bin/aries profiles/codex-tb2-fix-git-openai.json
```

`setup` prepares the benchmark and container images without contacting the
model. During a run, ARIES keeps the model credential in the harness only;
task commands do not receive it. The task image must support the selected
Linux architecture and provide `/bin/sh`, `mkdir`, `chmod`, and `rm` for bridge
staging and cleanup. Native command execution also needs the requested shell.
The bridge stages about 300 MiB of binaries per active task.

Native commands inherit the task image's environment, including toolchain
variables such as `CARGO_HOME` and `RUSTUP_HOME`. ARIES disables login shells
so shell startup does not replace the image's `PATH`; omit `login` or set it
to false in native tool calls. The model-key variable remains explicitly
excluded from native task commands.

## Evidence and validation

Private harness artifacts include `config.toml`, `environments.toml`,
`trajectory.jsonl`, `stderr.log`, and `sessions/rollout-*.jsonl`; in
voice-frontend mode, `gateway.log` (the Gateway's log) replaces
`trajectory.jsonl` and `stderr.log`. `trajectory.jsonl` is the `codex exec --json` event
stream. Each rollout is Codex's own session record: session metadata and
instructions, turn context, events, and the response items exchanged with the
model, including tool calls and their outputs as Codex recorded them. Rollouts are retained byte for byte except that the model key is
replaced by `[REDACTED]`; a successful turn without one fails. Bridge artifacts
contain replayable native RPC inputs and must remain private. Each executor
call (a process, a filesystem request, or a handshake) is its own bridge
record, whose stdin holds that call's JSON-RPC requests. Release removes the
staged executor from the task sandbox before evaluation.

With the pinned CLI installed, `make integration` includes a real Codex
container, a deterministic local Responses endpoint, and the actual native
SSH executor. Missing CLI prerequisites are reported as a skipped test. The
voice-frontend tests also need FDB-v3's prepared root; see
[its integration tests](benchmarks/full-duplex-bench-v3.md#integration-tests).
Use `ARIES_CODEX_BINARY` to select another local path to the same pinned
binary. Unit and race tests need neither Docker nor a model service.

The integration is tied to the
[Codex `rust-v0.157.1` source](https://github.com/openai/codex/tree/rust-v0.157.1),
including `environments.toml` and `exec-server --listen stdio`. Review that
native contract before changing the pin. See the
[Codex SSH bridge](implementation/ssh-bridges.md#codex-ssh-bridge) for staging and cleanup, and
the [official configuration reference](https://developers.openai.com/codex/config-reference/)
for custom Responses providers.

## Task MCP servers and tasks without sandbox tools

A benchmark's task MCP servers (streamable HTTP URLs in the sandbox, such as
Full-Duplex-Bench v3's tool server) render as Codex's native
`[mcp_servers.<name>]` entries with `required = true`, so Codex fails the turn
rather than run without them; SSE and command servers are refused before
anything starts. A task that withholds sandbox tools gets an
`environments.toml` with `include_local = false` and no environment, so Codex
offers none of its shell, patch, or image-view tools.

## Voice-frontend mode

`harness.mode: "voice-frontend"` (Docker only) runs qwen-audio-agent's Gateway
in the harness runtime. It starts the `codex-acp` adapter, which runs the
staged pinned CLI as `codex app-server` with ARIES's `CODEX_HOME`, so
`config.toml`, `environments.toml`, and the `codex-ssh` remote executor apply
unchanged. `aries setup` builds `aries-local/codex-voicefrontend` from the
catalog's `codex.node` (with `codex.node_sha256` per architecture),
`codex.codex_acp`, and `qwen_audio_agent`. In this mode the model key reaches
Codex through a private `CODEX_HOME/.env`, so `model.api_key_env` must not
start with `CODEX_` in any letter case (Codex drops such names from `.env`) and
the key must not contain quotes or line breaks.
Codex runs only for a Gateway Task, so a run in which the frontend answered
without delegating has no rollout. Differences from `codex exec` are listed in
[voice modes](voice_mode.md#voice-frontend-per-harness).
