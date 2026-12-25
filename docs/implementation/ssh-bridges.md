# SSH bridge implementations

The managed bridges implement the [ToolBridge contract](../design/bridge.md).
They accept unauthenticated SSH clients and forward accepted commands through
the sandbox streaming capability; Docker execution is supplied by the sandbox
deployment through the Moby SDK.
The `hermes-grpc` bridge type uses the gRPC transport instead; see
[gRPC bridge](grpc-bridge.md).

The [native-serving contract](../../pkg/bridge/bridge.go) separates protocol
serving from the managed controller. One [SSH engine](../../pkg/bridge/ssh/bridge.go)
owns listeners, connections, streams, audit persistence and cleanup. The run's
shared bridge service generates one in-memory host key for the SSH handshake
and uses it across all sandbox listeners; clients need no keys or passwords.
The SSH dialects interpret native requests and prepare
commands; none owns sandbox lifecycle or a separate SSH server implementation.

OpenClaw's pinned container lacks an SSH binary, so ARIES stages the static Go
`aries-ssh-client` at `/opt/aries/bin/aries-ssh-client`. The
[OpenClaw client](../../pkg/bridge/ssh/openclaw/client) forwards the remote command
and streams unchanged without client authentication or host-key pinning. It validates its supported invocation
and private configuration, but does not parse shell grammar or translate paths.
The client owns OpenClaw's invocation/configuration subset and does not import
the server's command grammar. Shared SSH serving and root bridge lifecycle do not
import this harness-specific client. The server dialect is authoritative for
command acceptance. Refused commands produce server-side rejection evidence
without executing in the sandbox. After the audit latches an error, the bridge
refuses every new exec request and DSH stream-local channel, because it can no
longer record the operation. Exec refusal makes the client exit 255;
stream-local refusal rejects channel opening. Hermes and DSH use their images'
native OpenSSH.

The bridge runs the SSH server; `aries-ssh-client` is the separate client inside
the OpenClaw harness. Its argument parser recognizes the pinned invocation
`-F CONFIG -T -o RequestTTY=no openclaw-sandbox REMOTE_COMMAND`. This exact order
is a limitation of the supported client CLI, not an SSH protocol requirement.
The parser extracts the remote command unchanged. Configuration loading checks
the endpoint and OpenClaw's generated private config; the server dialect validates the command after
receiving the SSH exec request. Unsupported client options are rejected rather
than silently ignored.

## OpenClaw SSH bridge

The OpenClaw SSH dialect adapts the pinned native SSH backend to the live
sandbox. Before exposing its listener, its concrete server creates
`/aries/openclaw/openclaw-ssh-shared-8198076c/workspace` as a symlink to the
canonical task workdir. Setup uses a fixed root command so ordinary task
execution can retain its configured user. It refuses any preexisting workspace
entry and any symlink or non-directory ancestor; it never replaces task files or
changes existing directory permissions. The root workdir is supported by linking
the workspace to `/`. The same command creates `aries-skills-home` beside the
alias and links the task's `.openclaw` to it, so OpenClaw's copy of the skills
lies outside the task's files. It creates that directory rather than reusing
one, as it does the alias: a task that owns `.openclaw`, or an image that owns
the copy's own directory, keeps what it has and gets no copy. That link is the
only entry the bridge adds to the candidate's working directory, and while the
agent works the candidate sees it: in a Git task `git status` reports it as
untracked. Release removes it again while borrowed admission is still open,
before revocation and before the runner evaluates anything, so a benchmark that
captures the candidate's tree captures the working directory the task image
left. Only the link the bridge made is removed: an entry the candidate put at
that path is the candidate's own and stays. A removal the sandbox refuses is
reported rather than logged, which leaves the control entry unreleased and the
occurrence out of evaluation. The alias and the copy stay with the sandbox.

OpenClaw's native runtime probe sees the prepared runtime directory and skips
workspace copying, which would otherwise clear the workspace and replace it
with the harness's own. The exact native skills clear and upload run, with only
their two provider-owned positional paths moved to that prepared directory and
with the copy left root-owned and read-only, so the agent reads the skills it is
told about and no harness scaffold reaches the candidate's files. Ownership
comes first because tar run by the superuser keeps each archive entry's own
owner, and both run whether or not the extraction succeeded: an upload that
fails partway must not leave the copy writable, since restoring write
permission is what lets OpenClaw's own script run at all. OpenClaw refreshes the
copy before each command it sends. A failure is reported to OpenClaw as success, as
draining it was, and the real exit code and cause reach the evidence. Native
runtime removal stays suppressed: it must not delete sandbox-owned state.

Ordinary shell scripts and environment assignments pass through unchanged,
including literal strings, heredocs, and dynamically constructed paths. Absolute
native workspace paths resolve through the real alias; absolute task paths keep
their original meaning. For the exact native cwd-validation command, the bridge
maps only the separate target/root arguments to the task directory, then runs
OpenClaw's own validation script. This supports existing relative and virtual
absolute subdirectory workdirs and retains native missing-directory and symlink
checks. OpenClaw uses the resulting canonical directory for execution. Its
upstream tool still rejects an explicit absolute `workdir` outside its native
workspace roots before contacting SSH.

The alias remains after bridge revocation so background sandbox processes can
continue using it. Runner removes it with the sandbox. This adds a small visible
filesystem scaffold, including for tasks whose workdir is `/`; bridge teardown
does not recursively delete it. Structured executed-command records and lossless
wire-side input follow the [bridge evidence contract](../design/bridge.md#evidence-and-substitution).

OpenClaw defaults `HOME` to its sandbox cwd. ARIES instead configures
`agents.defaults.sandbox.docker.env.HOME` as `/tmp`: at pin 2026.7.1 the SSH
backend also consumes this native environment setting. This keeps Go/npm/pip
caches outside ordinary task repositories without creating a home directory.
Native per-call environment overrides remain supported, including an explicit
`HOME` override. The bridge does not rewrite HOME or require four ordered
assignments. Each structured tool-call record names the actual HOME assignment
in `workspace_home` when present.

## Hermes SSH bridge

The Hermes dialect shares the SSH engine with OpenClaw while retaining its
different command grammar and request policy. Hermes
runs OpenSSH itself, so this bridge stages no SSH client binary and supplies
no client command. ARIES sets no `TERMINAL_SSH_KEY` and stages no client identity.
The pinned Hermes implementation adds `-i` only when a key path is configured.
Hermes retains its native
`StrictHostKeyChecking=accept-new` and offers no way to preload a known-hosts
file. That first-use behavior works with the service's stable host key, including
reconnections. ARIES supplies no known-hosts file and keeps no host-key artifact.

Recorded against Hermes v2026.5.29.2 and re-verified unchanged against
v2026.8.31, the accepted grammar is exactly four payload shapes: the two fixed
bootstrap probes `echo 'SSH connection established'` and `echo $HOME`, and
`bash -c` / `bash -l -c` with one canonically `shlex.quote`-encoded script.
A harness may open more than one SSH session per run — v2026.8.3 opens two —
so the grammar is applied per connection and carries no run-level state. Scripts carry embedded newlines and
nested quoting, so the canonical single-token encoding OpenClaw uses does not
apply. Anything else is refused. Hermes multiplexes every command onto a single
ControlMaster connection and sends an `env` request on each channel before the
exec; the bridge refuses that request and keeps the channel open, because
closing it would drop every command.

The decoded `bash` token is resolved to the absolute `/bin/bash` before it
reaches the sandbox, which requires an absolute command path and performs no
PATH lookup of its own. Every command starts in the sandbox's own workdir, but
that alone does not decide where it runs: Hermes's script first runs
`builtin cd -- <cwd> || exit 126`, with the call's `workdir` or else its
configured directory. The bridge therefore reports the sandbox workdir on its
endpoint (`ToolEndpoint.Workdir`), and the Hermes harness gives Hermes that
directory as its terminal `cwd` (see [harness implementation](harnesses.md#hermes)), so both name the same place.

Hermes's remaining payloads belong to its `~/.hermes` file sync — `mkdir -p`,
`tar xf -`, `tar cf -`, `rm -f` — and ARIES denies them by policy. The sync set
is built from `iter_sync_files`, which includes credential files, and the remote
is the exact container the verifier later inspects, so allowing it would both
place credentials in the evaluated sandbox and pollute it with Hermes scaffold.
Denial is safe and was verified against the real harness: Hermes catches the
failure, logs one warning, rolls its sync state back, and continues running
commands normally; because nothing was pushed, its teardown sync-back then
suppresses itself. Refusals are recorded with a distinct `denied` status so
evidence separates policy from a protocol violation.

## Codex SSH bridge

Codex `0.157.1` has no SSH client of its own. Its native `environments.toml`
names a program that Codex spawns and speaks exec-server JSON-RPC to over
stdio. ARIES points that entry at `aries-codex-ssh`, a static helper staged
into the Codex harness like OpenClaw's client. The helper's
[executor](../../pkg/harness/codex/executor) keeps Codex's one logical session
and gives every call its own SSH exec with the fixed remote command
`aries-codex-exec-server-v1`, over one SSH connection, as OpenSSH's
ControlMaster does for Hermes. Each exec runs a fresh native
`codex exec-server --listen stdio` in the task sandbox:

- One-shot requests (`initialize`, `fs/*`, environment queries) open a
  channel, complete that server's handshake, send the request, and close the
  channel once the response arrives.
- `process/start` opens a channel that stays open until the server reports
  `process/closed`. Writes, signals, and `process/terminate` for that process
  go to the same server, so tty, signals, process-group termination, and the
  environment policy stay native. A request for a process whose server has
  closed gets the answer an exited process would get.
- Server-originated requests are renumbered so IDs from different servers
  cannot collide, and their responses return to the right server.

The executor reads only routing fields (`id`, `method`, `processId`) and
forwards every message unchanged. Each call is therefore one bridge record,
with ordinary per-command admission, evidence, and revocation as for OpenClaw
and Hermes. Every call starts a new executor process in the sandbox; the
binary is static and served from the page cache.

The [Codex dialect](../../pkg/bridge/ssh/codex/dialect.go) accepts only that
command and runs `codex exec-server --listen stdio` in the task workdir as the
task's exec user. The task image does not carry Codex, so the Runner-side
session stages the pinned static CLI into a root-level directory derived from
the sandbox ID before registration, and removes it with confirmed absence after
release is confirmed and before evidence collection. Staging is an optional
`SandboxStaging` dependency that wiring selects for `codex-ssh`; the shared
lifecycle never imports the dialect. Staging runs before the agent acts, so it
uses the image's own `/bin/sh`, `mkdir`, and `chmod`; removal runs the task's
`/bin/sh` and `rm` like any other sandbox exec, and a sabotaged `rm` fails Stop
rather than leaving the executor silently.

When a channel's input ends, its exec-server shuts down and terminates the
processes it started (`exec-server/src/server/transport.rs` in the pinned
source). When Codex exits, the executor closes every open channel. As for the
other bridges, revocation does not scan or kill sandbox processes beyond that.

Codex also accepts a `url` (WebSocket) environment with session resume. A
WebSocket bridge would need a second protocol engine with its own admission,
evidence, and revocation, and resumable sessions would keep processes alive
across disconnects; the per-call executor reuses the shared SSH engine instead.

## DSH SSH bridge

The [DSH adapter](../../pkg/bridge/ssh/dsh/bridge.go) installs the version-matched,
credential-free helper runtime at `/tmp/aries-dsh-runtime` inside the borrowed
sandbox before opening its listener. DSH's native OpenSSH uses a ControlMaster
connection and a pinned helper invocation, rather than one shell command per
tool call. Its private known-hosts file contains the service's scanned public key.

The [dialect](../../pkg/bridge/ssh/dsh/dialect.go) accepts only that helper command
and `direct-streamlocal@openssh.com` channels for native helper sockets. Socket
connections execute inside the same sandbox, never on the bridge host. DSH
retains authentication of individual forwarded streams and its native helper
heartbeat/lease; the ARIES control plane adds no assignment lease.

The image ships separate ARIES extensions without rewriting the installed DSH
packages. Before the Bash tool returns a background job ID, the
[DSH extension](../../pkg/harness/dsh/lifecycle.mjs) asks the helper to mark
the process for retention. This includes jobs promoted to the background
after a timeout. The reply confirms the mark, not the handoff. The request
uses the existing helper connection and carries no model credentials.

The SSH helper does not load the harness's extension configuration, so the
bridge loads a [helper adapter](../../pkg/harness/dsh/helper-extension.mjs)
at startup with Node's `--import` flag. The adapter installs the
[task-side subprocess provider](../../pkg/harness/dsh/task-runtime.mjs).
During helper shutdown, that provider leaves marked jobs running in the task
sandbox and passes any open output pipes to a task-owned drainer. Background
children of completed commands also stay in the sandbox. The harness
releases job registrations without reporting that those jobs exited.

Ordinary commands keep their native arguments, output, and cancellation.
Explicit `job_kill` still terminates the process range. On helper shutdown,
remaining foreground or explicitly cancelled ranges use native host-exit
termination so transport closure cannot interrupt cleanup. The adapters use
internal interfaces from DSH `0.2.0-rc.2`. Recheck the handoff when upgrading
DSH.

Output pipes can stay open even when a descendant uses `setsid` and outlives
the original process group. The drainer confirms its readers are ready before
the helper releases the original readers. A startup failure propagates and
leaves the helper responsible for cleanup.
After harness teardown, output from surviving processes is drained without
producing further harness session events. The drainer's resource use belongs
to the sandbox.

The image identity includes the extension files. The helper handshake still
verifies the original, unmodified helper digest.

Helper transfers and protocol streams use `StreamProtocol`, preserving the
native frame limits without a cumulative exec byte cap. For oversized streaming
input, SSH auditing records the total byte count and marks truncation. With raw
logging enabled, the bounded prefix is retained in `ssh_raw.log` and the
structured record names that file. With raw logging disabled, no input prefix
bytes are retained and the structured record states that omission. These records
describe transport operations; model-facing tool calls and timing remain in
DSH's durable sessions.
The harness CLI's stdout/stderr and collected sessions have separate
[evidence bounds](harnesses.md#deepseek-harness-dsh).

## Source and limitations

The application owns one `aries-bridge` service and one shared Docker network
per run. Each Runner receives a fresh bridge session. Registering a sandbox
creates its own SSH listener, borrowed executor, audit writer, and evidence
directory inside that service. Releasing it leaves other sessions and the
service available, including when there are no active sessions.

The sandbox exports its stable `sandbox_id` and exact deployment binding. Its
borrowed adapter validates immutable runtime identity and task ownership through
the service's injected deployment backend and exposes streaming execution
without sandbox creation or deletion. Child wiring owns that backend client.
Tool traffic never calls back into Runner. Command validation, user defaults,
and workdir defaults use the same sandbox helper as direct sandbox execution.
Deployment resolves the harness-facing endpoint from the shared runtime and the
listener's actual port. The native server reports its local binding without
discovering a container IP or choosing Docker routing. Network ownership follows the
[task-environment contract](../design/deployment.md#taskenvironment-operations-and-ownership).

Control uses plaintext, unauthenticated gRPC with three operations:
`RegisterSandbox`, `GetSandbox`, and `ReleaseSandbox`. Registration supplies the
target binding and task metadata once; subsequent calls use only `sandbox_id`.
The service keeps independent registration and release state for each sandbox.
Caller timeouts do not cancel service-owned admission or cleanup. A lost
registration response is reconciled by looking up the same sandbox; only a
confirmed absent registration permits resubmission of the identical request.
Definitive target or registration errors do not trigger replay.

The ARIES control plane stages no SSH client credentials and adds no assignment
leases or controller-liveness checks.
Runner explicitly releases its session during task cleanup. The run owner stops
the shared service after tasks finish and removes the network after its
containers are gone. An abrupt controller crash can leave owned runtimes and
networks requiring operator cleanup.

Stop closes tool admission and bridge-owned listeners/connections/handlers,
finalizes and collects that sandbox's evidence. Service shutdown separately
confirms shared runtime removal. Harness
completion is authoritative for completed tool calls; revocation neither scans
nor kills sandbox processes. The live sandbox remains available for evaluation.
If a child exits before any harness receives access, the controller can confirm
access closure from its stopped state. If access was exposed, an exit without finalized evidence remains
an error even after runtime removal. This is an evidence failure, not a requirement
to prove sandbox processes have stopped. Remote artifact names are checked and
mapped into local bridge evidence paths; remote
absolute paths are never exposed as local files. Failed cleanup retains ownership
for retry.
Each structured and raw tool record carries `sandbox_id` and that sandbox's
local sequence number, alongside run/task and exact runtime metadata. Evidence
is collected into the task's `bridge/` directory. Shared runtime ownership is
recorded under `infrastructure/bridge/`; per-task `bridge/runtime.json` records
the session's sandbox and target binding to that shared runtime.

The wire contract is [control.proto](../../pkg/bridge/control/v1/control.proto).
`make proto-tools` installs the pinned compiler/plugins and verifies the compiler
archive checksum. `make proto` invokes protoc to regenerate checked-in bindings;
never edit generated binding files manually.

See the [OpenClaw dialect](../../pkg/bridge/ssh/openclaw/dialect.go),
[OpenClaw grammar](../../pkg/bridge/ssh/openclaw/grammar.go),
[Hermes dialect](../../pkg/bridge/ssh/hermes/dialect.go),
[Hermes grammar](../../pkg/bridge/ssh/hermes/grammar.go), and
[DSH dialect](../../pkg/bridge/ssh/dsh/dialect.go).
Shared engine and dialect tests cover accepted commands, private evidence,
revocation, cancellation, and denied sync.
