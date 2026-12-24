# gRPC bridge implementation

The gRPC transport implements the [ToolBridge contract](../design/bridge.md)
for runs with `bridge.type: "hermes-grpc"`. It is the second transport of the
shared tool bridge, beside [SSH](ssh-bridges.md). One transport serves a whole
run; see [transports](../design/bridge.md#transports).

The [gRPC server](../../pkg/bridge/grpc/bridge.go) is a
[NativeServer](../../pkg/bridge/bridge.go) in the shared `aries-bridge` child.
The [child wiring](../../internal/app/wiring/bridge/child.go) creates one server
for each registered sandbox. Each server binds the listener that the launch
configuration supplies, and serves one borrowed executor. Its endpoint has
protocol `grpc`, user `aries`, and the sandbox workdir. The server is
plaintext and authenticates no caller, as SSH and control do. It makes no
SSH host key. The task container serves nothing and runs no daemon: every call
reaches it through the execution backend of the run, the Docker Engine API or
`kubectl exec` on Kubernetes. The ARIES Hermes plugin calls the gRPC
transport in the Hermes process; see
[Hermes over gRPC](harnesses.md#hermes-over-grpc).

## Grant services

The [grant listener](../../pkg/bridge/grpc/e2b.go) also registers `process.Process`,
`filesystem.Filesystem` and `aries.sandbox.v1.FileTransfer`. The control listener
does not. Hermes still uses `aries.sandbox.v1.Sandbox`.

Docker supports the process service with pipes and terminals, the
[filesystem service](#docker-filesystem) and [file transfers](#docker-file-transfers).
Kubernetes does not support these new services yet.
The bridge rejects unsupported operations
before dispatch with `UNIMPLEMENTED` and `google.rpc.ErrorInfo` reason `UNSUPPORTED`.
The message and detail metadata identify the backend, operation and applicable
mode, such as `pipes`, `pty`, `range` or `recursive`. A comma separates
concurrent modes, such as `recursive,relative-home`. The bridge does not read client
stream contents to identify modes when the entire operation is unavailable.

At registration the [borrowed target](../../pkg/bridge/target/identity.go)
uses the configured numeric UID. For an image default, it runs `/usr/bin/id -u`
with the grant's execution settings. Kubernetes also uses the image user
for `0:0`. The bridge verifies UID zero with the same probe in that case.
If verification fails, the grant has no verified identity.
The bridge runs `/usr/bin/getent passwd UID` for a known UID
to verify the guest account name and absolute home. Neither backend guarantees
these tools or an account entry. Missing information does not prevent legacy
registration. Relative file paths use only the verified guest home, never
the task workdir, host account or inherited `HOME`. Without a home, requests
with a visible relative path report mode `relative-home`.

On the new services, `Authorization: Basic` selects a user, not a credential.
The password has no effect. Omit selection or supply the grant's decimal UID
or verified guest name. Conflicting or unverifiable selections return
`PERMISSION_DENIED`. No caller selection triggers a guest lookup.

The services share admission, cancellation and evidence with `Sandbox`.
Release closes admission, joins handlers and seals the grant's evidence.
An incomplete stop or audit failure prevents confirmed revocation.
Closing a connection does not confirm that a guest process exited.

### Docker process lifetime

The [process service](../../pkg/bridge/grpc/process.go) keeps one Docker
attachment per command. The first process or filesystem operation stages the static
[guest executable](../../cmd/aries-guest/main.go) from the bridge image
at a random root-owned path directly below `/`. The sandbox must allow
upload and execution there. The grant owns one bounded upload. Canceling
the first observer does not cancel the upload for other callers.
The helper uses the grant user and no listener.
It starts the executable with the supplied argument vector, not a shell
command string. Request environment entries replace inherited values.
The default directory is the task workdir. Relative `cwd` values use the
verified home. Without a terminal, omitted `stdin` opens a pipe.
`false` selects `/dev/null`.

Only successful launch produces `start` with the guest PID. A positive
`connect-timeout-ms` on `Start` sets a timer for that child, not its
descendants. A blocked observer or control reply cannot delay the timer.
An observer deadline does not set this timer. `List` returns
live commands with the original configuration and optional tag. `Connect`
selects one command by PID or tag in the same grant. A live tag need not
be unique. An unknown selector returns `NOT_FOUND`. An absent selector
returns `UNIMPLEMENTED`.

Pipes send stdout and stderr separately. A terminal merges both in `pty`
events. Each current observer
can slow the producer. With no observers, the bridge drains and discards
output. It never replays bytes. An idle stream sends a keepalive after
90 seconds by default. A positive `keepalive-ping-interval` selects the
interval in seconds. When the direct child exits, the helper forwards the
bytes still in both pipes. For a terminal it reads the remaining queued
bytes without waiting for a descendant to close the terminal. The
[terminal drain](../../cmd/aries-guest/terminal.go) bounds this final read
by the Linux terminal buffer sizes. Observers receive `end` and the RPC completes.
If a descendant keeps an output open, the helper drains and discards later
bytes without delaying the exit event or release.
For 30 seconds a late observer receives only `start` and `end`. Reuse of
a PID or tag replaces the corresponding lookup. Release clears both.
`Start` and `Connect` each record one observation. `ProcessExit` records
the observed exit separately, with the original tool call ID and guest PID.

Release closes the attachment input. The guest parent stops the child timer,
closes the signal handle and stops input before it confirms release. It
closes the pipe or interrupts terminal writes without closing the terminal.
It can still drain output and
wait for the child. The bridge removes the staged file with `/bin/rm`
as root and verifies absence. An ambiguous launch is not retried. If
the attachment fails without an exit or release confirmation, the bridge
cannot confirm revocation. Evaluation must not start.

### Docker process controls

The [controls](../../pkg/bridge/grpc/controls.go) select only live commands.
`SendInput` writes bytes to the selected pipe or terminal. `StreamInput`
selects a command with `start`, writes `data` in order and ignores keepalives.
Another `start` selects a new command. After observed exit, a new input
frame returns `NOT_FOUND` even if a new child has the same tag.
Closing the stream leaves input open.
Cancellation cannot undo a write. `CloseStdin` sends pipe EOF. It also
succeeds on a closed or disabled pipe while the command is live.
Writing to the wrong or closed channel or closing terminal input returns
`FAILED_PRECONDITION`. Send terminal control bytes as `pty` input.

With `pty` present, `Start` opens a controlling terminal through `/dev/ptmx`
and `/dev/pts`. `Update` sets its size. Dimensions use the low 16 bits
and default to zero. A pipe resize returns `INTERNAL`. Without `pty`,
`Update` only checks the live selector.

`SendSignal` accepts `SIGTERM` and `SIGKILL`. The guest uses a Linux
`pidfd` from launch, never a numeric PID lookup or a process group.
Success confirms the signal call, not exit. The bridge does not retry
an ambiguous signal. A blocked input write does not prevent a signal
or release. The child's wait result supplies the separate `end` event.

### Docker filesystem

The [filesystem service](../../pkg/bridge/grpc/filesystem.go) runs the
[guest helper](../../internal/guestfs/files_linux.go) as the grant user.
It sees the live sandbox, including mounted paths. Absolute paths stay
absolute. Relative paths and `~/` use the verified home. Another user's
home prefix is invalid. The helper resolves links in the sandbox.

- `Stat` returns the entry's size, modification time, permission string
  and ownership. It reports names when available and numeric IDs otherwise.
  A link has its own identity and takes its type and mode from its target.
  A dangling link has unspecified type. Extended attributes under `user.e2b.`
  supply optional metadata without the prefix.
- `MakeDir` creates parents. It reports `ALREADY_EXISTS` for an existing
  directory and `INVALID_ARGUMENT` for a file. `ListDir` excludes the root.
  Depth zero means one level. The walk follows a root link but does not
  descend through links below it.
- `Move` creates destination parents before the rename, even if the source
  is missing. `Remove` removes a tree and succeeds if it is already absent.

The [watch methods](../../pkg/bridge/grpc/watch.go) use Linux `inotify`.
`WatchDir` sends `start` only after installation, then relative names and
idle keepalives. Cancellation stops only that stream's watcher. `CreateWatcher`
returns a grant-local ID after installation. Its watcher outlives that RPC.
`GetWatcherEvents` drains the queue without replay. A terminal error, including
kernel queue overflow, takes priority over queued events. `RemoveWatcher`
invalidates the ID. Unknown IDs return `NOT_FOUND`.

Recursive watches cover existing directories and add new subtrees as the
helper receives notifications. A change before installation can be missed.
Entry data is optional and can be absent after a concurrent change. The
helper rejects detected network mounts by default. Allowing them does not
guarantee delivery.

On release the bridge closes input to each watcher and drains its output.
It must receive confirmation that the descriptor closed and verify a successful
helper exit. A lost attachment alone cannot confirm disposal. Unconfirmed
disposal blocks evaluation.

### Docker file transfers

The [transfer service](../../pkg/bridge/grpc/transfer.go) uses the same guest
account and path rules as the filesystem service. The
[wire contract](../../pkg/bridge/grpc/e2b/transfer/transfer.proto) defines
the frames, metadata limits and error codes. The
[guest helper](../../internal/guestfs/transfer_linux.go) streams file bytes.
It rejects virtual files on procfs, sysfs and cgroup v1 and v2 mounts with
`UNIMPLEMENTED` and mode `virtual-file`. It does not detect every virtual
filesystem. A directory is not a regular file (`FAILED_PRECONDITION`).

- `ReadFile` returns the full file size and entry before the requested bytes.
  Omit length to read through EOF. Zero length returns only the header.
  A positive length at EOF or any offset past EOF returns `OUT_OF_RANGE`.
- `WriteFiles` requires a header, the declared byte count and an end frame
  per file. Each end frame publishes one file. Close the request stream
  between files to receive the ordered entries. The helper creates parents,
  follows an existing link to its regular target and preserves permission bits.
  Each file replaces the full metadata map. The helper rejects aliases of
  earlier destinations, including links to the old and new files.
- `Compose` copies regular sources in order, including repeated sources.
  It rejects aliases to the destination and does not copy source metadata.
  Only after publication does it try to remove the source entries.
  A removal failure does not undo publication.

The helper stages each file beside its destination and publishes it by
rename. Open descriptors and hard links keep the old bytes. Cancellation
discards unfinished stages, not earlier publications. A lost reply does not
prove that a rename failed. Check the destination before retrying.

The helper checks the stage and destination identities again before rename.
It does not overwrite a new entry at an initially absent destination. It
checks ownership before removing an unpublished stage. These checks do not
lock directory entries. A concurrent change can occur between a check and
the rename or removal. Avoid concurrent changes to the same paths.

Compose checks for input closure between bounded copies. A blocked kernel
operation can delay cancellation. After a possible mutation, release requires
confirmation of stage disposal and helper exit. A lost guest attachment or
failed stage removal can block evaluation. An application error with confirmed
cleanup does not block evaluation.

## Origin

The typed operations of this transport are modeled on the process and
filesystem services of E2B. E2B runs a daemon, `envd`, inside each sandbox, and
its SDK gives an agent typed calls to run a command, stat a path, and read or
write a file. ARIES keeps the idea of typed sandbox calls. It serves them from
outside the sandbox, from the bridge. The Hermes messages are not the E2B messages;
see [Comparison with E2B](#comparison-with-e2b).

### E2B design

The E2B facts here are for SDK release 2.62.0
([`3a90417`](https://github.com/e2b-dev/E2B/tree/3a904178b2f1d1c40fd2ba1c2ad9a10f43896bf1))
and `envd` 0.8.0 in the infrastructure release 2026.30
([`f32ee8a`](https://github.com/e2b-dev/infra/tree/f32ee8a2a50052f32e3632ceb451111a98dd5104)).

- `envd` is one Go daemon. It runs as root in each sandbox, a Firecracker
  microVM, and listens on port 49983
  ([unit file](https://github.com/e2b-dev/infra/blob/f32ee8a2a50052f32e3632ceb451111a98dd5104/packages/orchestrator/pkg/template/build/core/rootfs/files/envd.service.tpl#L26-L52)).
  An orchestrator on each node runs the microVMs, and sandbox traffic goes
  through E2B proxies
  ([architecture](https://github.com/e2b-dev/infra/blob/f32ee8a2a50052f32e3632ceb451111a98dd5104/docs/ARCHITECTURE.md#L15-L27)).
- The process service has `Start`, `Connect`, `List`, `SendInput`,
  `StreamInput`, `CloseStdin`, `SendSignal`, and `Update`
  ([process.proto](https://github.com/e2b-dev/infra/blob/f32ee8a2a50052f32e3632ceb451111a98dd5104/packages/envd/spec/process/process.proto#L5-L21)).
  `Start` streams events: start, output data, end, and keepalive. The
  filesystem service has `Stat`, `ListDir`, `MakeDir`, `Move`, `Remove`, and
  watch calls
  ([filesystem.proto](https://github.com/e2b-dev/infra/blob/f32ee8a2a50052f32e3632ceb451111a98dd5104/packages/envd/spec/filesystem/filesystem.proto#L7-L20)).
  It has no read or write call.
- File content moves over plain HTTP, not over RPC. `GET /files` returns a
  whole file, and it honours the HTTP `Range` header
  ([download](https://github.com/e2b-dev/infra/blob/f32ee8a2a50052f32e3632ceb451111a98dd5104/packages/envd/internal/api/download.go#L120-L172)).
  `POST /files` creates the parents and overwrites the file. It is not atomic:
  `envd` truncates the file in place as root, then writes
  ([upload](https://github.com/e2b-dev/infra/blob/f32ee8a2a50052f32e3632ceb451111a98dd5104/packages/envd/internal/api/upload.go#L54-L95)).
- Both SDKs use the Connect protocol with the JSON codec, not binary protobuf
  ([Python](https://github.com/e2b-dev/E2B/blob/3a904178b2f1d1c40fd2ba1c2ad9a10f43896bf1/packages/python-sdk/e2b/envd/client_shared.py#L29-L60)).
  `envd` itself serves plain HTTP/1.1
  ([server](https://github.com/e2b-dev/infra/blob/f32ee8a2a50052f32e3632ceb451111a98dd5104/packages/envd/main.go#L305-L319)).
- A caller proves access with an access token in the `X-Access-Token` header.
  The `/files` routes also accept a signed URL, with an optional expiry
  ([auth](https://github.com/e2b-dev/infra/blob/f32ee8a2a50052f32e3632ceb451111a98dd5104/packages/envd/internal/api/auth.go#L88-L160)).
- The SDK is a library in the process of the agent. `commands.run` starts
  `/bin/bash -l -c` with the command
  ([SDK](https://github.com/e2b-dev/E2B/blob/3a904178b2f1d1c40fd2ba1c2ad9a10f43896bf1/packages/python-sdk/e2b/sandbox_sync/commands/command.py#L448-L481)).
  The `files` object has `read`, `write`, `list`, `exists`, `get_info`,
  `remove`, `rename`, and `make_dir`
  ([SDK](https://github.com/e2b-dev/E2B/blob/3a904178b2f1d1c40fd2ba1c2ad9a10f43896bf1/packages/python-sdk/e2b/sandbox_sync/filesystem/filesystem.py#L118-L700)).

## Service

The wire contract is [sandbox.proto](../../pkg/bridge/grpc/v1/sandbox.proto),
package `aries.sandbox.v1`. `make proto` regenerates its checked-in bindings
with the control API. The service has five procedures:

- `Exec` opens one bidirectional stream per command. Send `Start` first, with
  the script, login flag, optional PTY, and initial stdin. The bridge validates
  the request and registers the command for cancellation with the borrowed grant.
  A closed grant refuses admission with `UNAVAILABLE`. The bridge sends
  `Accepted` before dispatch. Admission does not prove
  launch. The bridge runs `/bin/bash -c SCRIPT` (or `/bin/bash -l -c SCRIPT`)
  in the task workdir as the task user. Separate streams can run concurrently.
  Send more `Stdin` in order. `CloseStdin` closes the input pipe and leaves controls
  open. Repeating it has no effect; later stdin is an error. Half-close ends
  all client messages and closes the input pipe. For a terminal, half-close sends
  no terminal byte, and explicit `CloseStdin` is invalid.
  `Output` carries stdout, stderr, or merged terminal bytes. `Finished` follows
  the last output and reports the backend exit code, reason, and truncation.
  Read to clean RPC completion. A nonzero command exit is a normal result.
  Backend errors end the RPC without `Finished`. A lost stream has no known
  outcome; never retry the command. Docker returns its inspected exec status:
  a setup failure can share a status such as 127 with a shell exit. There is no reattach operation.
  Deploy matching bridge and plugin images: the earlier unary RPC is incompatible.
- `Stat` reports existence, type (regular, directory, other), size, and
  permission bits. A missing path gives `exists=false` with status OK.
- `ReadFile` streams a header (file size and `truncated`), then content chunks
  of the first `max_bytes` bytes. Zero `max_bytes` reads to the end of the
  file.
- `ReadLines` streams a window of lines from `first_line` (1-based) for
  `max_lines` lines, and cuts each line at `max_line_bytes`. A summary comes
  last: `total_lines`, `size`, `ends_with_newline`, and `more`.
- `WriteFile` receives a header (path and size), then chunks. The file changes
  only if exactly `size` bytes arrive. A reader sees the old file or the new
  one. Missing parent directories are created. Parent directories that a
  failed write created remain, as with the `mkdir -p` of stock Hermes. The
  reply holds `bytes_written` and `created`.

File calls follow a symlink, and need an absolute path. The container root `/`
is a directory, as for any shell: `Stat` reports a directory, and `ReadFile`,
`ReadLines` and `WriteFile` refuse it, as any directory, with
`FAILED_PRECONDITION`. No archive or `cat` of a directory starts. A path under
a file, and a symlink whose target is missing, do not exist. The server maps
errors to gRPC codes ([file procedures](../../pkg/bridge/grpc/files.go)):

| Condition | Code |
| --- | --- |
| Relative path, bad range or line window, or a write stream that does not match its header | `INVALID_ARGUMENT` |
| Missing path (except `Stat`) | `NOT_FOUND` |
| Permission denied | `PERMISSION_DENIED` |
| Directory, not a directory, or not a regular file | `FAILED_PRECONDITION` |
| Cancellation by the client or by revocation | `CANCELED` |
| Any other sandbox failure | `INTERNAL` |

The file procedures use the typed file operations of the borrowed target; see
[transports](../design/bridge.md#transports). Docker implements them on the
archive API ([Docker](docker.md)), and Kubernetes with short shell scripts over
`kubectl exec` ([Kubernetes](kubernetes.md)). Reads act as root on Docker, and
as the container user on Kubernetes, which is root on every current benchmark
image. A write acts as the user of the agent's shell (the exec user, or the
image `USER`). It checks write access and creates the missing parents as that
user, and renames the file into place as that user. So the task image must
supply `/bin/sh` and the commands that a write runs; see [Limits](#limits). A
path that this user cannot write, or an existing file that it cannot write,
gives `PERMISSION_DENIED`, and nothing changes. A write that is canceled before
its rename never lands. A rename that has started runs to its end, and the call
reports its real result.

## Limits

- Docker supports pipes and a native PTY. Kubernetes uses its normal pipe
  backend, with its [kubectl exit-status limits](kubernetes.md); it rejects PTY
  requests before admission. Apptainer does not support Hermes over gRPC.
  Neither supported backend can interrupt one execution. `Accepted` reports
  `supports_interrupt=false`; `Interrupt` receives `InterruptUnsupported` and
  the command continues. Cancellation closes access without proof of exit.
- Hermes drains stdout and stderr separately and returns stdout first. A
  foreground model call still waits for completion. Explicit background commands
  use the Hermes launcher and log polling as before.
- On Docker, an `Exec` ends only when the output of the command closes
  ([Docker exec](../../pkg/deployment/docker/exec.go)). A background child that
  keeps the output open, for example `cmd &` with no redirect, thus blocks the
  call until the child exits. SSH uses the same backend and does the same.
- On Docker, typed stat, read and line reads use the archive API of the daemon.
  This API cannot see `/proc`, `/sys`, `/dev` or tmpfs mounts (`/dev/shm`,
  `--tmpfs`); see [Docker](docker.md#runtime-creation-and-execution). A typed
  read reports a file there as missing, also through a symlink such as
  `/etc/mtab`, while `cat` in the shell reads it. A typed write into a tmpfs
  path fails with `INTERNAL` "sandbox file access failed": the upload goes into
  the directory under the mount, and the rename cannot find it.
- On Kubernetes, `stat` reports size 0 for a `/proc` file. So `read_file` of
  such a file returns "File is empty (0 bytes)", while `cat` in the shell reads
  it ([Kubernetes files](../../pkg/deployment/kubernetes/files.go)).
- Typed calls and the shell see the filesystem differently. Typed stat and read
  act as root (on Docker, through the daemon). Search, patch reads, delete and
  move run in the shell as the agent's user. So `read_file` can report a file
  as missing that `search_files` finds, and can read a file that the shell
  cannot. See [transports](../design/bridge.md#transports) and
  [Hermes over gRPC](harnesses.md#hermes-over-grpc).
- On Docker, an agent that owns a parent directory can swap it for a symlink
  between the access check and the upload of a write. The daemon then puts the
  temporary file, as root, in the symlink target; see
  [Docker](docker.md#runtime-creation-and-execution).
- On Docker, a typed write needs `/bin/sh`, `mkdir`, `mv` and `/bin/rm` in the
  task image ([Docker files](../../pkg/deployment/docker/files.go)). On
  Kubernetes, the file scripts also need `stat`, `readlink`, `cat`, `chmod` and
  `wc`.
- The service has no targeted signal, reattach, list, move or remove call; see
  [Comparison with E2B](#comparison-with-e2b). Hermes does list, move and
  remove with shell commands through `Exec`.
- The plugin reuses one gRPC channel for each Hermes environment and does not
  retry failed calls. One `read_file` of a text file makes three calls: a stat,
  a read of the first 1000 bytes, and the line read. Hermes over SSH reuses one
  ControlMaster connection.
- Initial stdin over 16 MiB is refused before dispatch. Later `Stdin` messages
  are limited to 64 KiB each and 16 MiB in total including initial input.
  Excess input ends the RPC with `RESOURCE_EXHAUSTED`. Previously accepted
  bytes may already have reached the command. Input validation and interrupt
  refusal continue when the backend stops reading stdin. The command reads all
  accepted input bytes before it sees the end of the pipe. A workdir that is not
  shell-neutral gives `FAILED_PRECONDITION` before dispatch.
- The bridge sends up to 16 MiB per output source in chunks of at most 64 KiB.
  It counts all observed bytes and marks truncation if it drops bytes. Docker
  and Kubernetes enforce their own 16 MiB limit first: exceeding it is a
  backend error. PTY output has a single limit. The transport permits 64 MiB
  per message to accommodate initial stdin and message framing.
- File content has no size bound. It moves in 64 KiB chunks. The server holds
  one chunk at a time, plus written content up to 16 MiB for the audit.
- A `WriteFile` above 16 MiB runs. The audit keeps no content for it: the
  record holds a size note with `stdin_encoding` `size-omitted`, and the true
  `stdin_bytes` and `sha256`. SSH is different: stdin above 16 MiB fails the
  SSH command and latches an audit error, so that session's evidence fails.
- The [audit](../../pkg/bridge/internal/bridgekit/audit.go) of one sandbox
  session is at most 256 MiB, for `tool-calls.jsonl` and the raw log together.
  Printable written content up to 16 MiB and printable `Exec` stdin are inline
  and count toward this cap. After the cap, every later call gets `UNAVAILABLE`,
  `Stop` returns the latched error, release fails, and the task is not
  evaluated; see [Revocation](#revocation).

## Revocation

`Stop` first marks the session revoked. After that, every procedure is refused
with `UNAVAILABLE`, nothing reaches the executor, and the refusal is recorded
as `rejected`. After the audit latches an error, for example at its size cap,
every procedure is also refused with `UNAVAILABLE`, because the bridge can no
longer record a call.
`Stop` then cancels the running calls and stops the server.
The server waits for its handlers (`WaitForHandlers`), and `Stop` seals the
audit only after the handlers and transport workers return. Thus no record arrives after the
seal. If the context of `Stop` expires first, the session stays pending, and a
later `Stop` can try again. `Stop` is idempotent.

A canceled call closes its backend execution and may leave its command running
in the sandbox, as for SSH. A canceled call, also one that passes its
deadline, is recorded as `canceled`. A tool error, also one that a call returns
during cancellation, stays in the record and does not fail revocation.
Only a handler join that does not end and a failure to seal the audit prevent
confirmed release; see [lifecycle](../design/bridge.md#lifecycle-cancellation-and-failure).

## In-process client

The [ARIES Hermes plugin](../../pkg/harness/hermes/plugin/__init__.py) runs
inside the Hermes process. It reads the bridge address from
`plugins.entries.aries.settings.grpc_target` in the rendered `config.yaml`.
It opens a plaintext gRPC channel on first use, disables HTTP proxies, and
reuses the channel for commands and typed file calls. The environment closes
it during cleanup. No executable is copied into the harness for this
transport.

A foreground command sends `Start` and half-closes. Hermes drains output
through its process handle, which supports cancellation. It returns stdout followed by stderr
when `Finished` and clean RPC completion arrive. Truncation adds a notice.
A transport or backend error returns 255. A timeout cancels only this stream.

For typed file calls, the plugin sends `Stat`, `ReadFile`, `ReadLines`, and
`WriteFile` directly. A status of `NOT_FOUND`, `PERMISSION_DENIED`,
`INVALID_ARGUMENT`, `RESOURCE_EXHAUSTED`, or `FAILED_PRECONDITION` maps to
file status 1, 2, 3, 4, or 5, respectively. Other failures map to 255.
Hermes reports these failures as tool errors, not as a shell fallback.
Content moves in chunks, but a complete read is assembled for Hermes's file
tool. Each file call has a deadline of three times the Hermes terminal
timeout (540 s with the default 180 s). If it expires, Hermes reports a
`timed out after <N>s` tool error. One file call can run several operations
in the sandbox, but Hermes gives each shell command only the terminal timeout.

The plugin reads the id of the running Hermes tool call from its context
variable and sends it as gRPC metadata `aries-tool-call-id` on each call.
There is no id outside a tool call. The bridge accepts one value of at most
128 bytes, made of `A-Z`, `a-z`, `0-9`, `.`, `_`, `:`, and `-`. It refuses
other values with `INVALID_ARGUMENT` before the call reaches the sandbox.

## Evidence

The gRPC transport writes `tool-calls.jsonl` with the same rules as SSH,
through the shared [audit writer](../../pkg/bridge/internal/bridgekit/audit.go);
see [bridge evidence](../run-results.md#bridge-evidence). The
[gRPC records](../../pkg/bridge/grpc/audit.go) have these differences:

- For `Sandbox`, `operation_class` is an [E2B operation class](#e2b-operation-classes):
  `exec`, `stat`, `read`, or `write`. The other services record the RPC name,
  such as `Start` or `Stat`, without request content. Process input records
  count submitted bytes with `stdin_encoding` set to `omitted`. The count
  does not prove delivery. Terminal output counts toward `stdout_bytes`.
- An `Exec` record has `path` `/bin/bash`, the exact `argv`, the script as
  `command`, and the SHA-256 of the script as `command_hash`. For a PTY,
  `stdout_bytes` counts all merged terminal output. A failed or canceled Exec
  has exit code -1 in the audit; it has no exit code on the wire.
- A file call has no exit code, so its record has exit code -1 and an empty
  `command_hash`. `status` is `completed`, `failed`, `canceled`, or `rejected`.
- `WriteFile` content follows the stdin rules: printable UTF-8 is inline as
  `stdin`, and binary content is a `binary-omitted` marker.
- `ReadFile` and `ReadLines` record the path and the bytes sent as
  `stdout_bytes`, never the content. Both are a `read`; the read window tells
  them apart. A `ReadFile` with a limit records `max_bytes`, and a whole-file
  read records no window. A `ReadLines` records `first_line`, `max_lines`, and
  `max_line_bytes` when it is not zero. It records `total_lines` (also 0 for an
  empty file) only when it returned a summary.
- `sha256` is the hex digest of the content that a completed file call moved.
- `truncated` is set when `Exec` output was cut (never with the Docker backend,
  see above), when a `ReadFile` range ends before the end of the file, or when
  `ReadLines` has more lines.
- `tool_call_id` is the `aries-tool-call-id` metadata of the call, also on a
  refused call. A call without the metadata has no `tool_call_id`. A call
  refused for a bad id has none either.
- gRPC records have no `request_type` or `want_reply`. Those fields are SSH only.

`grpc_raw.log` is opt-in through `bridge.retain_raw_log` and has mode 0600. Each
call is one record between `--- ARIES GRPC CALL BEGIN ---` and
`--- ARIES GRPC CALL END ---`. The fixed-order `key=value` lines are
`sequence`, `sandbox_id`, `timestamp`, `operation_class`, `status`, `run_id`,
`task_id`, `container_id`, `path`, `login`, `script`, `stdin_bytes`, `stdin`,
`read_bytes`, and `sha256`, with the escapes of `ssh_raw.log`. The log keeps
the `Exec` script and stdin and the `WriteFile` content (or the size note above
16 MiB). A read keeps only its path, byte count, and digest. The log never
holds output or read content.

### E2B operation classes

Each `Sandbox` record names the E2B operation of its call in `operation_class`.
The mapping is one-to-one:

| `operation_class` | ARIES procedure | E2B `envd` call |
| --- | --- | --- |
| `exec` | `Exec` | `process.Process/Start` |
| `stat` | `Stat` | `filesystem.Filesystem/Stat` |
| `read` | `ReadFile` and `ReadLines` | `GET /files` |
| `write` | `WriteFile` | `POST /files` |

E2B has no call that reads lines. `ReadLines` is a `read` too, and the read
window fields tell the two ARIES procedures apart.

This is a label mapping. It is not E2B wire compatibility and not E2B log
compatibility. E2B publishes no format for a tool-call log, so there is no
format to match. The `envd` log is a free-form operational log for E2B. It
does have a `process_end` line with `stdout_bytes` and `stderr_bytes` for a
process
([source](https://github.com/e2b-dev/infra/blob/f32ee8a2a50052f32e3632ceb451111a98dd5104/packages/envd/internal/services/process/handler/handler.go#L560-L618)).

These fields of a gRPC record have no E2B counterpart:

- `sha256`, the digest of the content that a file call moved.
- `stdin_bytes`, `stdout_bytes`, and `stderr_bytes`, the byte counts. Only the
  `process_end` log line above has a similar count.
- The read window: `max_bytes`, `first_line`, `max_lines`, `max_line_bytes`,
  and `total_lines`.
- `truncated`.
- `tool_call_id`, the id of the harness tool call.
- `started_at`, the time the bridge started the call.

## Comparison with E2B

The E2B column is for the revisions in [E2B design](#e2b-design). The ARIES
column is this transport.

| Axis | E2B | ARIES gRPC transport |
| --- | --- | --- |
| Server place | `envd` in each microVM, as root | The shared bridge child, outside the sandbox; the task container runs nothing |
| Wire | Connect protocol, JSON codec; HTTP/2 to the E2B edge, HTTP/1.1 into the microVM | gRPC, protobuf binary, plaintext |
| Commands | Long-lived processes with streamed events, PTY, signals, and reattach | One stream per command; Docker PTY, no targeted signal or reattach |
| Caller controls | Command, arguments, environment, directory, user | Script, stdin, login, and optional PTY; the bridge sets the workdir and passes no environment |
| File calls | `Stat`, `ListDir`, `MakeDir`, `Move`, `Remove`, watch, and `/files` | `Stat`, `ReadFile`, `ReadLines`, and `WriteFile`; list, move, and delete stay on the shell |
| File content | Separate HTTP route, whole file, `Range` supported | The same gRPC service in 64 KiB chunks, with a byte limit or a line window |
| Write | Truncates in place as root; no size check | Exact size, temporary file and rename as the agent's user |
| Missing path | An error | `exists=false` for `Stat`, with status OK |
| Authentication | Access token or signed URL | None; plaintext on the run network |
| Revocation | None for one session; access ends with the sandbox | Every call is refused with `UNAVAILABLE`, handlers are joined, and the audit is sealed before evaluation |
| Timeouts | A request header can limit a process; closing the stream does not stop it | No server deadline; the harness cancels command calls and sets file-call deadlines |
| Output limits | No byte limit found | 16 MiB for each of stdout and stderr; 64 MiB for a message |
| Evidence | Operational log for E2B; no tool-call format | `tool-calls.jsonl` for each sandbox call, and an optional raw log |
| Sandbox runtime | Firecracker microVM | Docker or Kubernetes container |

### Common to both

- A typed call for each file operation. Stat, read, and write are separate from
  command execution.
- The command runs as `/bin/bash -l -c SCRIPT`. ARIES uses `-l` only when
  `login` is set.
- Stdout and stderr are separate. A non-zero exit code is a result, not a
  transport error.
- A write creates the missing parent directories.
- A file read acts as root on Docker.
- A canceled call can leave its command running in the sandbox.
- A protobuf schema defines the calls. The codec is a free choice.

### Different on purpose, and why

- **No daemon in the task container.** The bridge is outside the sandbox. It
  owns the access to the sandbox, so it can revoke the access before
  evaluation; see
  [lifecycle](../design/bridge.md#lifecycle-cancellation-and-failure).
- **ARIES messages for Hermes.** The separate [grant services](#grant-services)
  do not replace the Hermes client protocol; see [supported](../supported.md) and
  [deployment](../design/deployment.md).
- **A narrow request.** `Exec` carries only the fields that ARIES honours. It
  has no directory, environment, or reattach.
- **No authentication, but revocation for each session.** The research network
  is trusted. Isolation comes from the exact sandbox binding and from
  revocation before evaluation; see
  [control and native protocols](../design/bridge.md#control-and-native-protocols).
- **Atomic write as the agent's user.** A reader sees the old file or the new
  one. A typed write reaches only what the agent's own shell can write; see
  [transports](../design/bridge.md#transports).
- **`ReadLines` and `max_bytes`.** Only the requested window crosses the wire.
- **Bounded streaming output.** Each source and chunk has a bound; see [Limits](#limits).
- **No server deadline.** The harness owns the timeout; see
  [In-process client](#in-process-client).
- **Evidence for each call.** Each sandbox call has a record with `sandbox_id`
  and a sequence number; see
  [evidence](../design/bridge.md#evidence-and-substitution).

## Tests

The [E2B schema tests](../../pkg/bridge/grpc/e2b/README.md) check the pinned
process and filesystem descriptors and the separate ARIES transfer service.
They call all 20 RPC paths on a local fixture. The
[grant tests](../../pkg/bridge/grpc/e2b_test.go) check the same routes on
the tool listener, including refusal details, user selection and release.
The [process tests](../../pkg/bridge/grpc/process_test.go) cover observation,
grant isolation and attachment loss. The [Docker tests](../../pkg/bridge/grpc/process_integration_test.go)
check the generated client, exit retention and child survival on release and loss.

[Server tests](../../pkg/bridge/grpc/bridge_test.go),
[file tests](../../pkg/bridge/grpc/files_test.go) use a fake executor.
The [plugin checks](../../pkg/harness/hermes/testdata/plugin_check.py) use a
fake gRPC server in the ARIES Hermes image. The
[managed integration test](../../pkg/bridge/managed_integration_test.go)
runs `hermes-grpc` through the real bridge image. The
[Hermes tools test](../../pkg/harness/hermes/tools_integration_test.go)
runs real Hermes tools over the gRPC transport; see
[Hermes over gRPC](harnesses.md#hermes-over-grpc).
