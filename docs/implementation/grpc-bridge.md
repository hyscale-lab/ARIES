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

## Purpose and boundary

The transport gives one harness typed access to one exact sandbox. It records
each sandbox call and revokes the access before evaluation.

```mermaid
flowchart LR
    C[Client<br/>Hermes plugin or native gRPC client] -->|native gRPC, plaintext| L[Grant listener<br/>pkg/bridge/grpc]
    R[ARIES Runner] -.->|register and release| K[Control listener<br/>pkg/bridge/control]
    K -.->|start and stop| L
    L -->|Sandbox procedures| B[Execution backend<br/>pkg/deployment/docker or kubernetes]
    L <-->|JSON lines on one exec attachment| G[Guest helper<br/>cmd/aries-guest]
    B -->|starts the helper in the sandbox| G
    B -->|Docker Engine API or kubectl exec| S[Task sandbox]
    G --> S
```

The ownership rule puts each concern in one place:

- **Protocol handling: `pkg/bridge/grpc`.** This package holds the services,
  admission, status mapping, process and watcher state, and the evidence
  records. It imports no backend package. It reaches the sandbox only through
  the borrowed target ([`target.Borrowed`](../../pkg/bridge/target/target.go)).
- **Backend mechanics: `pkg/deployment/<backend>`.** A backend holds how a
  command runs and how a file reaches the sandbox. Docker, Kubernetes and
  Apptainer implement `target.Backend`. The
  [child wiring](../../internal/app/wiring/bridge/child.go) selects one from
  the launch configuration (`ServeChild`).
- **In-sandbox logic: the guest helper.** The helper is
  [`cmd/aries-guest`](../../cmd/aries-guest/main.go) with
  [`internal/guestfs`](../../internal/guestfs/files_linux.go) and
  [`internal/guestprocess`](../../internal/guestprocess/process.go).
  `internal/guestfs` also defines the request and reply records that the
  bridge and the helper share.
- **The seam.** A backend that can place the helper in the sandbox implements
  `guestBackend` in [target.go](../../pkg/bridge/target/target.go):
  `PrepareGuest` and `RemoveGuest`. Docker and Kubernetes implement it.
  `SupportsGuest` is true when the backend implements the seam. When it is
  false, a call to a grant service returns `UNSUPPORTED` before dispatch if it
  passes checks 1 to 6 in
  [Admission and identity](#admission-and-identity). The refusal has the form
  in [Unsupported operations](#unsupported-operations).

## Grant services

The [grant listener](../../pkg/bridge/grpc/e2b.go) registers four services on
one listener:

- `aries.sandbox.v1.Sandbox` has five procedures. It is the legacy service.
  Hermes makes no call to it. The wire contract is
  [sandbox.proto](../../pkg/bridge/grpc/v1/sandbox.proto).
- `process.Process` has eight procedures. The schema is a byte-identical copy
  of the E2B schema. Hermes runs its commands through `Start`.
- `filesystem.Filesystem` has nine procedures. The schema is also an E2B copy.
  Hermes sends its stat through `Stat`.
- `aries.sandbox.v1.FileTransfer` has three procedures. This schema is an
  ARIES extension. Hermes sends its reads through `ReadFile` and its writes
  through `WriteFiles`.

The server always registers `Sandbox`. For a borrowed target, `registerE2B`
adds the three grant services. The control listener does not. The Hermes plugin
sends each command to `process.Process`, each stat to `filesystem.Filesystem`,
and each read or write to `aries.sandbox.v1.FileTransfer`. The schemas and
their pins are in
[E2B bridge schemas](../../pkg/bridge/grpc/e2b/README.md).

The listener speaks native gRPC only. It serves no Connect, no gRPC-Web, no
HTTP route and no reflection. The server permits 64 MiB for one message in
each direction. The [launch configuration](../../internal/app/wiring/bridge/launch.go)
binds it on `0.0.0.0` with port `0`. The child reports the port that it bound,
and the deployment resolves the address for the harness. The control listener
is separate. It serves `aries.bridge.control.v1.BridgeControl` and
`grpc.health.v1.Health`; see
[ToolBridge](../design/bridge.md#control-and-native-protocols).

The grant services share admission, cancellation and evidence with `Sandbox`.
Docker and Kubernetes serve them in the same way. The backends differ only in
how they [place and run the helper](#guest-helper). The sections on the
process, the filesystem and the transfers name the mechanism of Docker.

### Admission and identity

Each call to a grant service passes through `call` in
[e2b.go](../../pkg/bridge/grpc/e2b.go). The checks run in this order, and the
first failure ends the call:

1. A revoked session returns `UNAVAILABLE`.
2. A latched audit error returns `UNAVAILABLE`.
3. A malformed `aries-tool-call-id` returns `INVALID_ARGUMENT`.
4. The grant admits the call. A closed grant returns `UNAVAILABLE`.
5. A conflicting user selection returns `PERMISSION_DENIED`.
6. A relative path without a verified home returns `UNIMPLEMENTED` with mode
   `relative-home`.
7. A backend without guest support returns `UNIMPLEMENTED` with `UNSUPPORTED`.
8. The handler validates the request and runs. A handler that needs the helper
   places the helper and starts it before the operation. When the sandbox
   cannot hold the helper, or the process of the helper does not start, the
   call returns `UNIMPLEMENTED` with `UNSUPPORTED` and mode `guest-placement`.

A call that fails one of checks 1 to 7 reaches no sandbox. Check 8 reaches the
sandbox only to place and start the helper. The operation of the call does not
run when that fails. The grant keeps the result of the placement, so each
later call that needs the helper returns the same refusal without a new
placement. `List`, `Connect`, the process controls, `GetWatcherEvents` and
`RemoveWatcher` need no helper and keep their results. `call` records its
own `UNSUPPORTED` refusals with status `rejected`. They are a relative path
without a home, a backend without guest support, or a helper that did not
start. A handler that starts the helper marks its record `failed` before it
starts the helper. A refusal that the helper reports after it inspected the
sandbox, for example `virtual-file`, is recorded `failed`. A refusal with
status `CANCELED` or `DEADLINE_EXCEEDED` records `canceled`.

One grant has one execution user, resolved at registration. The
[borrowed target](../../pkg/bridge/target/identity.go) runs `GuestIdentity`
once, under a bounded context, before the listener serves. It keeps only the
fields that it verified: `UID`, `Name` and `Home`. It uses the configured
numeric UID. For an image default, it runs `/usr/bin/id -u` with the grant's
execution settings. Kubernetes also uses the image user for `0:0`. The bridge
verifies UID zero with the same probe in that case. If verification fails,
the grant has no verified identity. The bridge runs
`/usr/bin/getent passwd UID` for a known UID to verify the guest account name
and absolute home. Neither backend guarantees these tools or an account
entry. Missing information does not prevent registration.

The helper runs as the execution user of the grant. The bridge sets the
`User` of the helper command as for each command, and the backend selects that
user as it does for a legacy command: Docker in the exec, Kubernetes with
`setpriv`, or as the image user for `0:0` and for an empty user. The bridge
selects no other user for the helper. When the sandbox cannot run the helper
as that user, the process of the helper does not start, and the call returns
mode `guest-placement`; see [Launch refusal](#guest-helper). On Kubernetes, a
non-root execution user needs `setpriv` in the task image, as a legacy command
does; see
[Execution and transfer](kubernetes.md#execution-and-transfer).

On the grant services, `Authorization: Basic` selects a user; it does not
authenticate the caller. `matchesUser` applies these rules:

- No `authorization` header: the call uses the execution user of the grant.
- More than one `authorization` value: `PERMISSION_DENIED`.
- A scheme other than `Basic`: the bridge ignores the header.
- `Basic` with a value that is not standard `Base64` or has no colon:
  `PERMISSION_DENIED`.
- The user name is the text before the first colon. It must equal the decimal
  UID or the verified name of the grant. The password has no effect.
- Without a verified UID and name, every user name is refused.
- A selection never triggers a guest lookup. It selects no other account.

Relative file paths use only the verified home. `ResolvePath` expands `~` and
`~/`, and refuses `~other` with `INVALID_ARGUMENT`. The bridge never uses the
task workdir, a host account or the inherited `HOME` for this rule. The rule
resolves a path; it does not confine it, so `..` can leave the home. For the
filesystem service, an empty path resolves to the home. `FileTransfer`
refuses an empty path with `INVALID_ARGUMENT`.

Without a verified home, a request that names a relative path returns
`UNIMPLEMENTED` with mode `relative-home`. The mode of the operation comes
first, for example `range,relative-home`. `Start` checks `cwd`. The
filesystem service checks `path` and, for `Move`, `destination`. `WatchDir`
and `CreateWatcher` check `path`. `ReadFile` checks `path`. `Compose` checks
each source and the destination. `WriteFiles` checks the path of each header.

The five `Sandbox` procedures do not use the identity or the header. `Exec`
and `WriteFile` use the execution user of the grant. `Stat`, `ReadFile` and
`ReadLines` use no user. On Docker they act as root. On Kubernetes they act
as the image user. Hermes no longer calls them. See
[User of the legacy procedures](#user-of-the-legacy-procedures) and the
`Different:` items in [Limits](#limits).

### Unsupported operations

An operation that the backend cannot run returns `UNIMPLEMENTED` before
dispatch. The status has one detail, `google.rpc.ErrorInfo`, with reason
`UNSUPPORTED` and domain `aries.sandbox.v1`. Its metadata has these fields:

- `backend`: the backend of the grant, `docker` or `kubernetes`.
- `operation`: the base name of the method, such as `Start`.
- `mode`: only when a mode applies. The message is
  `backend <name> does not support <operation>`, then ` in mode <mode>`.

Only `UNSUPPORTED` has the `ErrorInfo` detail. An unknown method returns
`UNIMPLEMENTED` from gRPC, with no detail and no record.

The complete list of mode strings:

| Mode | When |
| --- | --- |
| `pipes` | `Start` without `pty`; `SendInput` with `stdin` |
| `pty` | `Start` with `pty`; `SendInput` with `pty`; `Update` with `pty` |
| `noop` | `Update` without `pty` |
| `range` | `ReadFile` with a nonzero offset or a set length |
| `recursive` | `WatchDir` or `CreateWatcher` with `recursive` |
| `relative-home` | A relative path without a verified home; a comma separates it from the mode of the operation |
| `guest-placement` | The sandbox cannot hold the helper, or the process of the helper did not start. On Kubernetes, an absent task workdir is one of the causes. A comma separates it from the mode of the operation |
| `virtual-file` | The helper finds a file on procfs, sysfs or a cgroup mount |
| `metadata` | The filesystem does not support extended attributes |

A comma separates concurrent modes, such as `recursive,relative-home` and
`pty,guest-placement`. The mode of the operation comes first. The helper
returns `virtual-file` and `metadata` as `UNIMPLEMENTED`; `exchange`
in [transfer.go](../../pkg/bridge/grpc/transfer.go) gives them the same
detail. The bridge does not read a client stream to find a mode when the
backend refuses the whole operation.

A request error keeps its plain status, without the detail. These errors come
from the handler, so the backend refusal comes first on a backend without the
guest path. A handler validates the request before it places the helper. An
invalid `cwd` on `Start` is then `INVALID_ARGUMENT`, also when the sandbox
cannot hold the helper:

| Condition | Status |
| --- | --- |
| Absent process selector, unsupported signal, absent input, absent input event | `UNIMPLEMENTED` |
| Absent executable, invalid `connect-timeout-ms`, invalid `cwd` | `INVALID_ARGUMENT` |
| Unknown process | `NOT_FOUND` |
| Wrong or closed input channel; `CloseStdin` on a terminal | `FAILED_PRECONDITION` |
| Resize of a pipe; failed guest control; absent file header | `INTERNAL` |

### Docker process lifetime

The [process service](../../pkg/bridge/grpc/process.go) keeps one Docker
attachment for each command. The attachment runs the
[guest helper](#guest-helper) in `process` mode. The first process, filesystem
or transfer call stages the static
[helper binary](../../cmd/aries-guest/main.go). The grant owns one bounded
upload. Canceling the first observer does not cancel the upload for other
callers. The helper runs as the execution user and opens no listener.

`Start` passes an executable and an argument vector, not a shell command
string. A name without a slash is looked up in the `PATH` of the sandbox. Each
request environment entry replaces an inherited value. The default directory
is the task workdir. A relative `cwd` uses the verified home. An invalid
`cwd` returns `INVALID_ARGUMENT`. Without a terminal, an omitted `stdin`
opens a pipe. `false` selects `/dev/null`.

Only a successful launch produces a `start` event with the guest PID. A failed
launch returns `INVALID_ARGUMENT`. A positive `connect-timeout-ms` on `Start`
sets a timer for that child, not for its descendants. The helper sends
`SIGKILL` to the child when the timer fires. A blocked observer or control
reply cannot delay the timer. An observer deadline does not set this timer.
The bridge does not retry an ambiguous launch.

An observer is a `Start` or `Connect` stream. Pipes send stdout and stderr
separately. A terminal merges both in `pty` events. Each current observer
must receive an event before the producer can continue, so a slow observer
slows the producer. With no observers, the bridge drains and discards output.
It never replays bytes. An idle stream sends a keepalive after 90 seconds by
default. A positive `keepalive-ping-interval` selects the interval in seconds.
Each event restarts the keepalive timer. An observer that goes away does not
stop the command. A later `Connect` attaches to it again.

When the direct child exits, the helper forwards the bytes still in both
pipes. For a terminal it reads the remaining queued bytes without waiting for
a descendant to close the terminal. The
[terminal drain](../../cmd/aries-guest/terminal.go) bounds this final read by
the Linux terminal buffer sizes. Observers receive `end` and the RPC
completes. If a descendant keeps an output open, the helper drains and
discards later bytes without delaying the exit event or release.

The grant retains the exit for 30 seconds. A late observer receives only
`start` and `end`. `List` returns live commands with the original
configuration and optional tag. `Connect` selects one command by PID or tag in
the same grant. A live command wins over a retained exit. A live tag need not
be unique. An unknown selector returns `NOT_FOUND`. An absent selector returns
`UNIMPLEMENTED`. Reuse of a PID or tag replaces the corresponding lookup, so
the earlier exit is no longer reachable through it. Release clears all
commands.

`Start` and `Connect` each record one observation. `ProcessExit` records the
observed exit separately, with the original tool call ID and guest PID.

Release closes the attachment input. The guest parent stops the child timer,
closes the signal handle and stops input before it confirms release. It
closes the pipe or interrupts terminal writes without closing the terminal.
It can still drain output and wait for the child. If the attachment fails
without an exit or release confirmation, the bridge cannot confirm revocation.
Evaluation must not start; see [Revocation](#revocation).

### Docker process controls

The [controls](../../pkg/bridge/grpc/controls.go) select only live commands.
Each control is one JSON record on the attachment of the command. Input and
the other controls use separate queues of one slot, so a blocked input write
does not prevent a signal or release.

`SendInput` writes bytes to the selected pipe or terminal. `StreamInput`
selects a command with `start`, writes `data` in order and ignores keepalive
events.
Another `start` selects a new command. After observed exit, a new input
frame returns `NOT_FOUND` even if a new child has the same tag.
Closing the stream leaves input open.
Cancellation cannot undo a write. `CloseStdin` sends pipe EOF. It also
succeeds on a closed or disabled pipe while the command is live.
Writing to the wrong or closed channel or closing terminal input returns
`FAILED_PRECONDITION`. Send terminal control bytes as `pty` input.

With `pty` present, `Start` opens a controlling terminal through `/dev/ptmx`
and `/dev/pts`. The helper opens that terminal inside the sandbox. The
transport of the backend carries no terminal on either backend: the exec runs
without a TTY, also through `kubectl exec`. `Update` sets the size of the
terminal. Dimensions use the low 16 bits
and default to zero. A pipe resize returns `INTERNAL`. Without `pty`,
`Update` only checks the live selector.

`SendSignal` accepts `SIGTERM` and `SIGKILL`. The guest uses a Linux
`pidfd` from launch, never a numeric PID lookup or a process group.
Success confirms the signal call, not exit. The bridge does not retry
an ambiguous signal. A blocked input write does not prevent a signal
or release. The child's wait result supplies the separate `end` event.

### Docker filesystem

Each call of the [filesystem service](../../pkg/bridge/grpc/filesystem.go)
starts one [guest helper](#guest-helper) in `filesystem` mode and runs one
request in it. The helper runs as the execution user. It sees the live sandbox,
including mounted paths. Absolute paths stay absolute. Relative paths and
`~/` use the verified home. Another user's home prefix is invalid. The helper
resolves links in the sandbox.

- `Stat` returns the entry's size, modification time, permission string
  and ownership. It reports names when available and numeric IDs otherwise.
  A link has its own identity and takes its type and mode from its target.
  A dangling link has unspecified type. The helper reports an entry that is
  neither a regular file nor a directory as a file. Extended attributes under
  `user.e2b.` supply optional metadata without the prefix.
- `MakeDir` creates parents. It reports `ALREADY_EXISTS` for an existing
  directory and `INVALID_ARGUMENT` for a file. `ListDir` excludes the root.
  Depth zero means one level. The walk follows a root link but does not
  descend through links below it.
- `Move` creates destination parents before the rename, even if the source
  is missing. `Remove` removes a tree and succeeds if it is already absent.

For a sandbox failure, the filesystem service reports an absent path as
`NOT_FOUND` and any other failure as `INTERNAL`. Only the transfer service
maps a permission error to `PERMISSION_DENIED` and a full disk to
`RESOURCE_EXHAUSTED`.

The [watch methods](../../pkg/bridge/grpc/watch.go) use Linux `inotify`.
`WatchDir` sends `start` only after installation, then relative names and
idle keepalive events. Cancellation stops only that stream's watcher. `CreateWatcher`
returns an ID that is local to the grant after installation. Its watcher
outlives that RPC.
`GetWatcherEvents` drains the queue without replay. A terminal error, including
kernel queue overflow, takes priority over queued events. `RemoveWatcher`
invalidates the ID. Unknown IDs return `NOT_FOUND`.

Recursive watches cover existing directories and add each new directory as
the helper receives notifications. A change before installation can be missed.
Entry data is optional and can be absent after a concurrent change. The
helper rejects detected network mounts by default. Allowing them does not
guarantee delivery.

On release the bridge closes input to each watcher and drains its output.
It must receive confirmation that the descriptor closed and verify a successful
helper exit. A lost attachment alone cannot confirm disposal. Unconfirmed
disposal blocks evaluation.

### Docker file transfers

The [transfer service](../../pkg/bridge/grpc/transfer.go) uses the same guest
account and path rules as the filesystem service. Each call starts one
[guest helper](#guest-helper) in `filesystem` mode. The
[wire contract](../../pkg/bridge/grpc/e2b/transfer/transfer.proto) defines
the frames, metadata limits and error codes. The
[guest helper](../../internal/guestfs/transfer_linux.go) streams file bytes
in chunks of at most 64 KiB. Each frame is one JSON line, and the bridge reads
the complete reply frame before it writes the next request; see
[Guest helper](#guest-helper). A `Ready` reply confirms that the helper
received a header or a chunk. The helper rejects virtual files on procfs,
sysfs and cgroup v1 and v2 mounts with
`UNIMPLEMENTED` and mode `virtual-file`. It does not detect every virtual
filesystem. A directory is not a regular file (`FAILED_PRECONDITION`).

- `ReadFile` returns the full file size and entry before the requested bytes.
  Omit length to read through EOF. Zero length returns only the header.
  A positive length at EOF or any offset past EOF returns `OUT_OF_RANGE`.
- `WriteFiles` requires a header, the declared byte count and an end frame
  per file. Zero bytes need no chunk. An empty batch is `INVALID_ARGUMENT`.
  Each end frame publishes one file. Half-close the request stream after the
  last end frame. The reply holds the entries in request order. The helper
  creates parents and follows an existing link to its regular target. A
  replaced file keeps its mode, the setuid, setgid and sticky bits included,
  and a new file gets `0644`. A dangling destination link is
  `FAILED_PRECONDITION`. Each file replaces the full metadata map. The helper
  rejects aliases of earlier destinations, including links to the old and new
  files.
- `Compose` copies regular sources in order, including repeated sources.
  It rejects aliases to the destination and does not copy source metadata.
  Only after publication does it try to remove the source entries.
  A removal failure does not undo publication. The destination of `Compose`
  follows the mode rule of `WriteFiles`. A destination that exists keeps its
  full mode. A new destination gets `0644`.

The helper stages each file beside its destination and publishes it by
rename. Open descriptors and hard links keep the old bytes. Cancellation
discards unfinished stages, not earlier publications. A lost reply does not
prove that a rename failed, so check the destination before you retry. Three
messages describe a lost reply: `files published; reply lost`,
`guest transfer lost; publication state unknown` and
`publication confirmed; guest exit not confirmed`. The status
`publication not confirmed` means that the reply to an end frame had no
entry.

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

### Guest helper

The helper binary is `aries-guest` from
[`cmd/aries-guest`](../../cmd/aries-guest/main.go). `make build` builds it with
`CGO_ENABLED=0`. The [bridge image](../../Dockerfile.bridge) copies it beside
`aries-bridge` to `/usr/local/bin/aries-guest`.

**Placement on Docker.** `PrepareGuest` in
[docker/guest.go](../../pkg/deployment/docker/guest.go) reads the binary beside
the running bridge executable. `StageGuest` uploads it as a tar archive
through the Docker Engine API to `/` in the sandbox. The path is
`/.aries-guest-` with a random suffix. The file has mode `0555` and owner
`0:0`. The sandbox must allow the upload and the execution of the file by the
execution user. The task image needs no tool for the placement.

**Placement on Kubernetes.** `PrepareGuest` in
[kubernetes/guest.go](../../pkg/deployment/kubernetes/guest.go) reads the same
binary beside the bridge executable, so the bridge image ships it on both
backends. `StageGuest` uploads it through `kubectl exec`, as the image user.
It tries three directories in this order: `/`, then `$HOME` of the image user
when it is absolute and not another candidate, then `/tmp`. The container
root is read-only for most non-root pods. `/tmp` is world-writable and often
mounted `noexec`, so it comes last. Each directory gets first one small call
that checks that the image user can write to it and search it. A directory
that fails the check gets no upload. The upload is one call,
`/bin/sh -c '<script>' sh <path>`, with the binary on stdin. The script
creates the file with mode `0555`, refuses an entry that exists and keeps the
bytes exact. After the upload, the backend runs the file with no arguments
through a shell wrapper. It accepts the candidate only when the exit code is
1 and stdout ends with the marker `aries-guest`: that is how `aries-guest`
answers a wrong argument count. kubectl also exits 1 when it fails before it
runs the file; then the marker is missing. Any other result rejects the
candidate. The backend removes the file and confirms its absence before it
tries the next directory. The bridge gives the placement 20 seconds. The
check, the upload and the self-check of one directory have a bound of 5
seconds, inside those 20 seconds. A kubectl that does not return ends there.
When an upload fails or does not return, the backend removes the file and
confirms its absence, and only then tries the next directory. When it cannot
confirm the absence, it stops. The longest path makes 16 `kubectl` calls,
three of them uploads of the helper. It comes when each directory takes the
file and refuses to run it. When the container root refuses the file with
exit 73, the path makes 13 calls. `TestStageGuestCountsItsCalls` counts both.
A slow cluster can exceed that bound. The grant then keeps that error for
each later call that needs the helper.

The task image needs `/bin/sh` and `cat` for the upload, and `chmod` for the
mode of the file. The removal below needs `rm` and `stat`. The file must be
executable by the execution user. On both backends, the grant owns one
upload: a second caller gets the result or the error of the first. The bridge
never repeats an ambiguous upload.

**Placement refusal.** The two backends report a sandbox that cannot hold or
execute the helper with `deployment.ErrGuestPlacement`, and the call returns
mode `guest-placement`. Docker wraps it when the daemon refuses the upload
for that container, for example for a root filesystem that is read-only.
Kubernetes wraps it only when the sandbox alone answered each directory: the
directory check refused the directory, the directory refused the file, the
upload ended with another exit code than 0 and 1, or the self-check ran the
file and the exit code was not 1. Each other failure keeps its own error: a
transport failure, an upload or a directory check that exits 1, a self-check
without the marker, a failed `$HOME` lookup and a removal that is not
confirmed. Docker has no self-check, so a sandbox that cannot execute
the file gives the launch refusal below.

**Launch refusal.** The helper itself exits with 0 or 1. A helper process that
exits with 126 or 127 did not start: the sandbox cannot execute the file
(126), or the file is absent (127). On Kubernetes the mode has two more
causes: the task workdir is absent, then the transport of the backend exits
126 before it starts the helper; and the task image has no `setpriv` for a
non-root execution user, then the exit is 127. See
[the guest helper](kubernetes.md#guest-helper-of-the-grant-services). Docker
reports the exit of the runtime as the exit of the exec and writes the text
of the runtime to stdout. The bridge
drops each complete line that is not a record, until the first record of the
helper. Each handler that starts the helper then returns mode
`guest-placement`, and nothing comes before it: no `start` event, no file
header and no stage. The call is recorded with status `rejected`, and the
release stays confirmed, because no attachment exists to lose. Each other
outcome of the launch keeps its behavior: `INTERNAL` for a filesystem call,
and `UNAVAILABLE` with an unconfirmed release for a process, a watch or a
transfer that sent a frame.

**Modes.** The first argument selects one of two modes. Any other argument
count or mode exits with status 1.

- `filesystem` runs one request. The request is one
  [`guestfs.Request`](../../internal/guestfs/files_linux.go) record: a
  filesystem operation, a read, a batch of writes, a compose or a watch.
- `process` runs one command. The first record is a
  [`guestprocess.Launch`](../../internal/guestprocess/process.go). The
  records that follow are `guestprocess.Control` records.

**Transport.** The bridge starts each helper process through one exec
attachment (`runGuest`). It sets `StreamProtocol`, so neither backend applies
its input limit or its output limit: not Docker, and not the `kubectl exec`
of Kubernetes. `OutputLimitBytes` then has no effect. Stdin and stdout carry
JSON lines. Stderr is discarded. Before the first record of the helper, the
bridge drops each complete line that is not a record, because Docker writes
there the text of a start failure. On Kubernetes, stdin takes writes after the
start and closes when the reader ends; that close is the release signal of
the helper. The helper stream has no terminal: `kubectl exec` runs with `-i`
and without `-t`. A `process` attachment stays open for the life of
the command. A filesystem call or a transfer uses one attachment for the
call. A watch attachment stays open until the watcher stops.

**Frame rule.** Each side reads the complete frame, including the line break
at its end, before it writes a reply (`ReadFrame`). A synchronous exchange
over one pipe can otherwise block at both ends. One buffered reader serves
each direction. A frame without its line break at EOF is
`io.ErrUnexpectedEOF`. It confirms nothing.

**Release confirmation.** The bridge joins each attachment and checks how it
ended:

- A `process` attachment confirms release with a `Released` event. Before
  that event, the guest parent stops the child timer, closes the `pidfd` and
  stops input. It can still drain output and wait for the child.
- A watch attachment replies `Disposed` and exits with status 0.
- A transfer replies `Disposed` after it removed its stage, and exits with
  status 0.

**File removal.** On Docker, `RemoveGuest` accepts only a path directly below
`/` with the guest prefix. It runs `/bin/rm -f` on the path as `0:0` and
verifies that the path is absent. The task image must supply `/bin/rm`. On
Kubernetes, `RemoveGuest` accepts an absolute, clean path whose last element
has the guest prefix. It runs `rm -f` on the path as the image user, then
confirms the absence with `stat`. On both backends, an absent path is a
success, and a removal that is not confirmed is an error.

**Transport loss.** An attachment that ends without its confirmation marks
the release as unconfirmed (`unconfirmedRelease`). The grant then fails to
release; see [Revocation](#revocation).

### Release of a grant

`Release` in [serve.go](../../pkg/bridge/serve.go) runs in this order:

1. `Revoke` closes the admission of the grant and cancels its admitted
   streams.
2. `Stop` marks the session revoked and cancels its calls.
3. The gRPC server stops and waits for each handler (`WaitForHandlers`). The
   bridge then joins the helper workers of the grant services.
4. The audit drains and seals. No record arrives after the seal.
5. `cleanup` in [process.go](../../pkg/bridge/grpc/process.go) stops the
   retention timers, removes the helper binary and reports an unconfirmed
   release.
6. The control server hashes the artifacts and reports `RELEASED`.

A failure from step 3 on leaves the state `RELEASING` with `cleanup_error`.
A later `Release` retries it. A tool error alone does not fail the release.

Release proves that a child of the grant can no longer receive input, resize
its terminal or receive a signal through the grant. It proves that no watcher
and no transfer stage of the grant remains. Closing a connection does not
confirm that a guest process exited. Only an observed exit proves that a
child terminated.

## E2B compatibility map

The E2B column names three groups: the 17 procedures of the two pinned
schemas, the six public HTTP operations of `envd`, and its private lifecycle
routes. See [E2B design](#e2b-design). The ARIES column names the method on
the grant listener. **Docker executes** and **Kubernetes executes** mean that
the guest helper performs the operation in the sandbox. Both backends serve
the same procedures and modes, with pipes and with a terminal. A relative
path without a verified home adds `relative-home` on either backend. A
sandbox that cannot hold the helper, or a helper process that does not start,
gives `guest-placement`; see
[Unsupported operations](#unsupported-operations). The Kubernetes column is
measured. One run at commit `d4dec621` called all 20 procedures and passed
12 phases of 12. The run was not repeated; see [Tests](#tests).

### E2B to ARIES

| E2B RPC | Matching ARIES RPC |
| --- | --- |
| `/process.Process/List` (unary) | `/process.Process/List`. Docker executes. Kubernetes executes. |
| `/process.Process/Connect` (server stream) | `/process.Process/Connect`. Docker executes. Kubernetes executes. |
| `/process.Process/Start` (server stream) | `/process.Process/Start`. Docker executes. Kubernetes executes. |
| `/process.Process/Update` (unary) | `/process.Process/Update`. Docker executes. Kubernetes executes. |
| `/process.Process/StreamInput` (client stream) | `/process.Process/StreamInput`. Docker executes. Kubernetes executes. |
| `/process.Process/SendInput` (unary) | `/process.Process/SendInput`. Docker executes. Kubernetes executes. |
| `/process.Process/SendSignal` (unary) | `/process.Process/SendSignal`. Docker executes. Kubernetes executes. |
| `/process.Process/CloseStdin` (unary) | `/process.Process/CloseStdin`. Docker executes. Kubernetes executes. |
| `/filesystem.Filesystem/Stat` (unary) | `/filesystem.Filesystem/Stat`. Docker executes. Kubernetes executes. |
| `/filesystem.Filesystem/MakeDir` (unary) | `/filesystem.Filesystem/MakeDir`. Docker executes. Kubernetes executes. |
| `/filesystem.Filesystem/Move` (unary) | `/filesystem.Filesystem/Move`. Docker executes. Kubernetes executes. |
| `/filesystem.Filesystem/ListDir` (unary) | `/filesystem.Filesystem/ListDir`. Docker executes. Kubernetes executes. |
| `/filesystem.Filesystem/Remove` (unary) | `/filesystem.Filesystem/Remove`. Docker executes. Kubernetes executes. |
| `/filesystem.Filesystem/WatchDir` (server stream) | `/filesystem.Filesystem/WatchDir`. Docker executes. Kubernetes executes. |
| `/filesystem.Filesystem/CreateWatcher` (unary) | `/filesystem.Filesystem/CreateWatcher`. Docker executes. Kubernetes executes. |
| `/filesystem.Filesystem/GetWatcherEvents` (unary) | `/filesystem.Filesystem/GetWatcherEvents`. Docker executes. Kubernetes executes. |
| `/filesystem.Filesystem/RemoveWatcher` (unary) | `/filesystem.Filesystem/RemoveWatcher`. Docker executes. Kubernetes executes. |
| `GET /files` | `Different:` `/aries.sandbox.v1.FileTransfer/ReadFile` (server stream) returns one byte range in 64 KiB chunks. It has no conditional request, no `gzip` encoding and no signed URL. Docker executes. Kubernetes executes. |
| `POST /files` | `Different:` `/aries.sandbox.v1.FileTransfer/WriteFiles` (client stream) sends explicit headers, sizes and end frames. Each file replaces the old one by rename; E2B truncates in place. Docker executes. Kubernetes executes. |
| `POST /files/compose` | `Different:` `/aries.sandbox.v1.FileTransfer/Compose` (unary) returns an `EntryInfo` and gRPC statuses, not HTTP results. Docker executes. Kubernetes executes. |
| `GET /health` | `Different:` `/grpc.health.v1.Health/Check` (unary) is on the control listener only. It reports control readiness, not the command or file backend. Both backends serve it. |
| `GET /envs` | None. No backend serves it. |
| `GET /metrics` | None. No backend serves it. |
| Private lifecycle routes as a group: `POST /init`, `POST /freeze`, `POST /unfreeze`, `POST /collapse`, `POST /memory/reclaim`, `POST /fsfreeze`, `POST /fsthaw`, `POST /upgrade` | None. `/aries.bridge.control.v1.BridgeControl/RegisterSandbox` and `/aries.bridge.control.v1.BridgeControl/ReleaseSandbox` on the control listener bind and release a grant. They do not manage the guest. |

### ARIES to E2B

| ARIES RPC | E2B counterpart |
| --- | --- |
| `/aries.sandbox.v1.Sandbox/Exec` (bidirectional stream) | `Closest:` `/process.Process/Start` |
| `/aries.sandbox.v1.Sandbox/Stat` (unary) | `Closest:` `/filesystem.Filesystem/Stat` |
| `/aries.sandbox.v1.Sandbox/ReadFile` (server stream) | `Closest:` `GET /files` |
| `/aries.sandbox.v1.Sandbox/ReadLines` (server stream) | None. |
| `/aries.sandbox.v1.Sandbox/WriteFile` (client stream) | `Closest:` `POST /files` |
| `/aries.sandbox.v1.FileTransfer/ReadFile` (server stream) | `Closest:` `GET /files` |
| `/aries.sandbox.v1.FileTransfer/WriteFiles` (client stream) | `Closest:` `POST /files` |
| `/aries.sandbox.v1.FileTransfer/Compose` (unary) | `Closest:` `POST /files/compose` |

The legacy `Sandbox/Exec` needs a second E2B call for input: `SendInput` or
`StreamInput`. For a command with stdin data, the Hermes plugin sends
`SendInput` and then `CloseStdin`.
E2B has no call that reads lines. `Sandbox/Stat` answers
`exists=false` with status OK for an absent path; E2B returns `not_found`.
The ARIES column of both tables is measured on Docker and on Kubernetes; see
[Tests](#tests). The E2B column comes from the sources in
[E2B design](#e2b-design); no run measured E2B.

Two facts hold for the whole map:

- ARIES serves native gRPC only. The E2B SDK speaks the Connect protocol, so
  it cannot call the grant listener. A native gRPC client can reuse the E2B
  service and message declarations of `process.Process` and
  `filesystem.Filesystem`.
- The control listener has no E2B counterpart except the health check above.
  `aries-tool-call-id` has no E2B counterpart.

## Origin

The typed operations of this transport are modeled on the process and
filesystem services of E2B. E2B runs a daemon, `envd`, inside each sandbox,
and its SDK gives an agent typed calls to run a command, stat a path, and read
or write a file. ARIES keeps the idea of typed sandbox calls. It serves them
from outside the sandbox, from the bridge. The grant services use the E2B
schemas for `Process` and `Filesystem`. The ARIES messages of the legacy
`Sandbox` service are not the E2B messages; see
[Comparison with E2B](#comparison-with-e2b).

### E2B design

The E2B facts here are for runtime
[`17530141`](https://github.com/e2b-dev/runtime/commit/17530141eaf09b873dd3fe0707398891fb44c063),
the revision that the repository pins for the two schemas, and for SDK
[`3740c668`](https://github.com/e2b-dev/E2B/commit/3740c6686fa2710fba329972d697659077358537).
The two RPC schemas are byte-identical copies; see
[E2B bridge schemas](../../pkg/bridge/grpc/e2b/README.md).

- `envd` is one Go daemon. It runs as root in each sandbox, a Firecracker
  microVM
  ([unit file](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/orchestrator/pkg/template/build/core/rootfs/files/envd.service.tpl#L26-L52)).
  It listens on TCP port 49983 by default
  ([server](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/main.go#L44-L52)).
  An orchestrator on each node runs the microVMs
  ([architecture](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/docs/ARCHITECTURE.md#L17-L29)).
- The process service has `Start`, `Connect`, `List`, `SendInput`,
  `StreamInput`, `CloseStdin`, `SendSignal`, and `Update`
  ([handlers](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/services/spec/process/processconnect/process.connect.go#L203-L247)).
  `Start` streams events: start, output data, end, and keepalive. The
  filesystem service has `Stat`, `ListDir`, `MakeDir`, `Move`, `Remove`, and
  watch calls
  ([handlers](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/services/spec/filesystem/filesystemconnect/filesystem.connect.go#L218-L268)).
  Neither service has a read or write call for file content. Both use
  handlers from `connect-go`
  ([Connect introduction](https://connectrpc.com/docs/introduction)).
- A terminated process keeps its exit event for 30 seconds, so a late
  `Connect` receives `start` and `end`
  ([retention](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/services/process/service.go#L30),
  [connect](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/services/process/connect.go#L19-L33)).
- File content moves over plain HTTP, not over RPC. `GET /files` serves the
  file with `http.ServeContent`, so it honours the HTTP `Range` header and
  conditional requests
  ([download](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/api/download.go#L190-L200)).
  `POST /files` takes `application/octet-stream` or `multipart/form-data`,
  creates the parents, and truncates the file in place as root
  ([upload](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/api/upload.go#L95)).
  `POST /files/compose` writes a temporary file and renames it over the
  destination
  ([compose](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/api/compose.go#L192)).
- `envd` registers six public HTTP operations: `GET /files`, `POST /files`,
  `POST /files/compose`, `GET /health`, `GET /envs`, and `GET /metrics`
  ([routes](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/api/api.gen.go#L1061-L1097)).
  `GET /health` answers `204` with no body
  ([health](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/api/store.go#L210-L218)).
  The listener also serves eight private lifecycle routes. The specification
  of `envd` marks seven as internal. `envd` registers `POST /upgrade` by hand
  ([route list](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/shared/pkg/proxy/envd_internal_routes.gen.go#L9-L16),
  [registration](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/main.go#L454)).
  The sandbox proxy refuses all eight on the public `envd` port
  ([proxy](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/shared/pkg/proxy/ingress.go#L52-L55)).
- The Python SDK uses the Connect protocol with the JSON codec
  ([codec](https://github.com/e2b-dev/E2B/blob/3740c6686fa2710fba329972d697659077358537/packages/python-sdk/e2b/envd/client_shared.py#L29-L60)).
- A caller proves access with an access token in the `X-Access-Token` header.
  `GET /health`, `GET /files`, `POST /files` and `POST /init` skip that
  check. The `/files` routes also accept a signed URL
  ([auth](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/api/auth.go#L27-L32),
  [signature](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/api/auth.go#L107-L166)).
  `Authorization: Basic` selects a guest account; the password is ignored
  ([user](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/permissions/authenticate.go#L15-L29)).
- The SDK is a library in the process of the agent. `commands.run` starts
  `["/bin/bash", "-l", "-c"]` with the command
  ([SDK](https://github.com/e2b-dev/E2B/blob/3740c6686fa2710fba329972d697659077358537/packages/python-sdk/e2b/sandbox_sync/commands/command.py#L248)).
  The `files` object has `read`, `write`, `write_files`, `list`, `exists`,
  `get_info`, `remove`, `rename`, `make_dir`, and `watch_dir`
  ([SDK](https://github.com/e2b-dev/E2B/blob/3740c6686fa2710fba329972d697659077358537/packages/python-sdk/e2b/sandbox_sync/filesystem/filesystem.py#L124-L700)).

## Service

`aries.sandbox.v1.Sandbox` is the legacy service. No caller of the Hermes
plugin remains on it. The plugin sends each command to `process.Process/Start`
and each file call to a grant service; see
[In-process client](#in-process-client). The service stays until its removal.
`Exec` is the only bidirectional RPC of the listener. The migration removes
each legacy RPC only after its callers move and its replacement passes on
every required backend. Not verified: the plan of the migration is not in this
repository.

The wire contract is [sandbox.proto](../../pkg/bridge/grpc/v1/sandbox.proto),
package `aries.sandbox.v1`. `make proto` regenerates its checked-in bindings
with the control API. The service has five procedures:

- `Exec` opens one bidirectional stream per command. Send `Start` first, with
  the script, login flag, optional PTY, and initial stdin. The bridge validates
  the request and registers the command for cancellation with the borrowed grant.
  A closed grant refuses admission with `UNAVAILABLE`. The bridge sends
  `Accepted` before dispatch. Admission does not prove
  launch. The bridge runs `/bin/bash -c SCRIPT` (or `/bin/bash -l -c SCRIPT`)
  in the task workdir as the execution user. Separate streams can run concurrently.
  Send more `Stdin` in order. `CloseStdin` closes the input pipe and leaves controls
  open. Repeating it has no effect; later stdin is an error. Half-close ends
  all client messages and closes the input pipe. For a terminal, half-close sends
  no terminal byte, and explicit `CloseStdin` is invalid.
  `Output` carries stdout, stderr, or merged terminal bytes. `Finished` follows
  the last output and reports the backend exit code, reason, and truncation.
  Read to clean RPC completion. A nonzero command exit is a normal result.
  Backend errors end the RPC without `Finished`. A lost stream has no known
  outcome; never retry the command. Docker returns its inspected exec status:
  a setup failure can share a status such as 127 with a shell exit. There is
  no reattach operation for `Exec`.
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

### User of the legacy procedures

`Exec` runs as the execution user. The four file procedures use the typed
file operations of the borrowed target; see
[transports](../design/bridge.md#transports).

`Stat`, `ReadFile` and `ReadLines` pass no user. Docker implements them on the
archive API, so they act as the daemon, that is, as root
([Docker](docker.md), [Docker files](../../pkg/deployment/docker/files.go)).
Kubernetes implements them with short shell scripts over `kubectl exec`
without a user, so they act as the image user ([Kubernetes](kubernetes.md),
[Kubernetes files](../../pkg/deployment/kubernetes/files.go)). That is root on
every current benchmark image.

`WriteFile` acts as the execution user. It checks write access and creates
the missing parents as that user, and renames the file into place as that
user. On Docker, the daemon uploads the temporary file. So the task image must
supply `/bin/sh` and the commands that a write runs; see [Limits](#limits). A
path that this user cannot write, or an existing file that it cannot write,
gives `PERMISSION_DENIED`, and nothing changes. A write that is canceled
before its rename never lands. A rename that has started runs to its end, and
the call reports its real result.

**Different:** each typed call of the Hermes plugin runs as the execution user
of the grant, reads included. The plugin sends no `authorization` header, so
the helper in the sandbox is that user; see
[Docker filesystem](#docker-filesystem). The differences are in
[Limits](#limits).

## Limits

This list is for the `Sandbox` service, the grant services and the Hermes
plugin that calls them. The last item, the audit cap, applies to every
service. The grant services set no byte limit on input or output; one gRPC
message is at most 64 MiB.

- Docker supports pipes and a native PTY. Kubernetes uses its normal pipe
  backend, with its [kubectl exit-status limits](kubernetes.md); it rejects PTY
  requests before admission. Apptainer does not support Hermes over gRPC.
  Neither supported backend can interrupt one execution. `Accepted` reports
  `supports_interrupt=false`; `Interrupt` receives `InterruptUnsupported` and
  the command continues. The Hermes plugin sends no `SendSignal`. Cancellation
  of a `Start` stream closes access without proof of exit.
- Hermes drains stdout and stderr separately and returns stdout first. A
  foreground model call still waits for completion. Explicit background commands
  use the Hermes launcher and log polling as before.
- On Docker, a legacy `Exec` ends only when the output of the command closes
  ([Docker exec](../../pkg/deployment/docker/exec.go)). A background child that
  keeps the output open, for example `cmd &` with no redirect, thus blocks the
  call until the child exits. SSH uses the same backend and does the same.
  **Different:** a Hermes command on `Process/Start` ends when its direct child
  exits. The helper drains and discards the output of a descendant; see
  [Docker process lifetime](#docker-process-lifetime).
- **Legacy typed reads only.** On Docker, the legacy stat, read and line
  reads use the archive API of the daemon. This API cannot see `/proc`,
  `/sys`, `/dev` or tmpfs mounts (`/dev/shm`, `--tmpfs`); see
  [Docker](docker.md#runtime-creation-and-execution). A legacy typed read
  reports a file there as missing, also through a symlink such as
  `/etc/mtab`. But `cat` in the shell reads it. A legacy typed write into a
  tmpfs path fails with `INTERNAL` "sandbox file access failed".
- **Legacy typed reads only.** On Kubernetes, the legacy `stat` reports size 0
  for a `/proc` file. So a legacy `read_file` of such a file returns "File is
  empty (0 bytes)"
  ([Kubernetes files](../../pkg/deployment/kubernetes/files.go)).
- **Different:** the typed calls of Hermes see tmpfs mounts, as the shell
  does. They read and write files there. A file on procfs, sysfs or a cgroup
  mount has a `Stat` entry with size 0. `ReadFile` refuses it with
  `UNIMPLEMENTED` and mode `virtual-file`. `read_file` of `/proc/version` is
  then a tool error. The helper does not detect every virtual filesystem.
- **Different:** the typed calls of Hermes act as the execution user, as the
  shell does. The legacy typed reads acted as root on Docker. For a file that
  only root can read, `Stat` sees the entry and `ReadFile` gives
  `PERMISSION_DENIED`. `read_file` is then a tool error with the text of the
  helper, for example `aries: open /work/secret: permission denied`. A path
  below a directory that the user cannot search gives `INTERNAL` on `Stat`.
  So `read_file` and `search_files` see the same files, except a file on a
  virtual mount. See [transports](../design/bridge.md#transports).
- **Legacy typed writes only.** On Docker, an agent that owns a parent
  directory can swap it for a symlink. That can occur between the access
  check and the upload of a write. The daemon then puts the temporary file, as
  root, in the symlink target; see
  [Docker](docker.md#runtime-creation-and-execution).
- **Legacy typed writes only.** On Docker, a typed write needs `/bin/sh`,
  `mkdir`, `mv` and `/bin/rm` in the task image
  ([Docker files](../../pkg/deployment/docker/files.go)). On Kubernetes, the
  file scripts also need `stat`, `readlink`, `cat`, `chmod` and `wc`. The
  typed calls of Hermes need no command of the image. They need the
  [guest helper](#guest-helper): the sandbox must hold its binary, and the
  binary must be executable there.
- The legacy `Sandbox` service has no targeted signal, reattach, list, move or
  remove call. On Docker the grant services supply them; see the
  [E2B compatibility map](#e2b-compatibility-map). Hermes does list, move and
  remove with shell commands through `Start`.
- The plugin reuses one gRPC channel for each Hermes environment and does not
  retry failed calls. One `read_file` of a text file makes three calls. The
  calls are `Stat`, `ReadFile` of the first 1000 bytes, and `ReadFile` of the
  whole file. A link costs one more `Stat`, for its target. Hermes over SSH
  reuses one ControlMaster connection.
- **Different: the cost of the line window.** The legacy `ReadLines` sent only
  the window. That was 22,000 bytes, 5 ms for a file of 1 MiB and 151 ms for
  64 MiB. The plugin computes the window over a streamed read of the whole
  file, because `total_lines` needs each newline. Measured on Docker,
  `read_file` of 1 MiB is 77 ms and 1,049,576 bytes on the wire. `read_file`
  of 64 MiB is 496 ms and 67,109,864 bytes. By that rate, 1 GiB is about 8 s
  and 1 GiB on the wire. The plugin holds one chunk in memory. The plugin sets
  no size limit for the window. The deadline of a file call is its only bound.
- For a legacy `Exec`, initial stdin over 16 MiB is refused before dispatch.
  Later `Stdin` messages are limited to 64 KiB each and 16 MiB in total
  including initial input. Excess input ends the RPC with `RESOURCE_EXHAUSTED`.
  Previously accepted bytes may already have reached the command. Input
  validation and interrupt refusal continue when the backend stops reading
  stdin. The command reads all accepted input bytes before it sees the end of
  the pipe. A workdir that is not shell-neutral gives `FAILED_PRECONDITION`
  before dispatch.
- **Different:** a Hermes command has no input limit at the bridge. Its stdin
  data is one `SendInput` message of at most 64 MiB. The command starts before
  that message arrives. `SendInput` returns after the helper wrote all bytes.
  Thus the command reads all input before `CloseStdin` ends the pipe.
- **Different:** a child can exit while its control is on the way to the guest.
  The bridge then answers the control with `NOT_FOUND`, `FAILED_PRECONDITION`
  or `UNAVAILABLE`. The first two answers are no failure of the command. For
  each other answer, the plugin waits up to 2 seconds for the `end` event. If
  the event comes, the plugin returns the result of the child. If not, the
  command fails with 255. The bridge records a late control as `rejected` or
  `failed`.
- A legacy `Exec` sends up to 16 MiB per output source in chunks of at most
  64 KiB. It counts all observed bytes and marks truncation if it drops bytes.
  Docker and Kubernetes enforce their own 16 MiB limit first: exceeding it is a
  backend error. PTY output has a single limit. The transport permits 64 MiB
  per message to accommodate initial stdin and message framing.
- **Different:** the bridge sets no output limit for a Hermes command. When
  one output source passes 16 MiB, the plugin fails the command with exit code
  255. The notice is `aries: invalid command output`. It cancels the `Start`
  stream, and the child runs on. A positive timeout stops the child with its
  timer. The legacy `Exec` on Docker returned `INTERNAL` for the same output,
  and no exit code.
- **Different:** a Hermes command without stdin data reads `/dev/null`. The
  legacy `Exec` gave it a closed pipe. Both give the end of the input at once.
- **Different:** the plugin passes a positive timeout of a command as
  `connect-timeout-ms`. The helper stops the child with `SIGKILL` at that time;
  a canceled legacy `Exec` could leave its command running. When the `end` event
  reports that stop, the plugin returns 124. It adds the Hermes text
  `[Command timed out after <N>s]`. Hermes gives the same result when its own
  deadline comes first. A child that another signal stops gives 128 and the
  number of the signal, as the legacy path did. It adds no notice.
- **Different:** the bridge evidence of a Hermes command holds no command text
  and no stdin content; see [Evidence](#evidence).
- **Legacy `WriteFile` only.** File content has no size bound. It moves in
  64 KiB chunks. The server holds one chunk at a time, plus written content up
  to 16 MiB for the audit.
- **Legacy `WriteFile` above 16 MiB.** The write runs. The audit keeps no
  content for it. The record holds a size note with `stdin_encoding`
  `size-omitted`, and the true `stdin_bytes` and `sha256`. SSH is different:
  stdin above 16 MiB fails the SSH command and latches an audit error, so that
  session's evidence fails.
- **Different:** file content has no size bound on the grant services, and it
  moves in 64 KiB chunks. A `WriteFiles` of 64 MiB by Hermes takes 2.4 s to
  4.1 s on Docker. The load of the host sets the time. A record of a grant
  service retains no content at any size; see [Evidence](#evidence).
- **Different: a dangling link as destination.** `WriteFiles` gives
  `FAILED_PRECONDITION`. The legacy write created a file at the target of the
  link. A link to a regular file is replaced at its target on both paths.
- **Different: a FIFO, a socket or a device.** `Stat` reports it as a file,
  with its mode text. The plugin reports `other` from the first letter of
  that text, as the legacy `Stat` did. `read_file` then keeps the not-regular
  error of Hermes. A direct read gives `FAILED_PRECONDITION`.
- **Different: a path below a file.** `Stat` gives `INTERNAL`. The legacy
  `Stat` answered `exists=false`.
- **Different: the text of a failed write.** The text is the text of the
  helper, for example `stat /work/c2/root-dir/new.txt: permission denied`.
  The legacy write gave `permission denied`. The status is the same, 2. A
  write that does not match its header gives `INVALID_ARGUMENT` with the text
  `invalid file boundaries or size`. The legacy text was `write stream does
  not match its header`. The old contents stay.
- **Different: a relative path.** The plugin refuses it before the bridge.
  The result is status 3 with the text of the legacy service. The audit holds
  no record of that refusal.
- **Different: a direct read of a directory.** `ReadFile` gives
  `FAILED_PRECONDITION` with the text `expected a regular file`. The legacy
  text was `not a regular file`. `read_file` keeps the not-regular error of
  Hermes on both paths.
- **Different: the reply of a write.** The plugin reports `bytes_written`
  only. `WriteFiles` has no `created` flag. Hermes does not read the reply of
  a successful write.
- The [audit](../../pkg/bridge/internal/bridgekit/audit.go) of one sandbox
  session is at most 256 MiB, for `tool-calls.jsonl` and the raw log together.
  Printable written content up to 16 MiB and printable `Exec` stdin are inline
  and count toward this cap. After the cap, every later call gets `UNAVAILABLE`,
  `Stop` returns the latched error, release fails, and the task is not
  evaluated; see [Revocation](#revocation).

## Backend matrix

The execution backend is the backend of the sandbox, selected independently of
the bridge placement; see [wiring](../../cmd/aries/wiring.go).

| Area | Docker | Kubernetes |
| --- | --- | --- |
| Grant services | The guest helper executes all 20 procedures. A sandbox that cannot hold the helper, or a helper process that does not start, gives `UNSUPPORTED` with mode `guest-placement` | The guest helper executes all 20 procedures, with the same refusal |
| Guest helper placement | One upload through the Engine API to `/`, with owner `0:0`. The task image needs `/bin/rm` for the removal | One `kubectl exec` upload as the image user to `/`, `$HOME` or `/tmp`, then a self-check. The task image needs `/bin/sh`, `cat` and `chmod`, and `rm` and `stat` for the removal |
| `Sandbox.Exec` | Docker exec with pipes or a native PTY | `kubectl exec` with pipes. A PTY request returns `FAILED_PRECONDITION` before dispatch |
| `Sandbox.Stat`, `ReadFile`, `ReadLines` | Docker archive API. They act as root | Short shell scripts over `kubectl exec`. They act as the image user |
| `Sandbox.WriteFile` | Acts as the execution user. The daemon uploads the temporary file | Acts as the execution user |
| Exit status of `Exec` | The inspected exit code of the exec | The exit code that kubectl reports. A nonzero exit can also be a kubectl failure |
| Exit status of `Process/Start` | The status of the guest child: the exit code, or `-1` with the text of the signal | The same status of the guest child. The stderr of kubectl does not reach the stream |
| [Target validation](../../pkg/deployment/docker/bridge.go) | Container ID, name, running state and ownership labels | [Pod](../../pkg/deployment/kubernetes/bridge.go) name equal to the sandbox ID, phase `Running`, no deletion, ownership labels and annotations |
| `0:0` as execution user | Root | The image user. `id -u` must confirm root, or the grant has no identity |

On Kubernetes, `kubectl exec` writes `command terminated with exit code N` to
stderr when the command exits with a nonzero code. The text follows the stderr
of the command and ends with one line break. The bridge forwards the stderr of
kubectl as command stderr, so the client receives that text at the end of
stderr. Only the legacy `Sandbox` procedures have this text. The helper
stream of the grant services discards the stderr of kubectl. The helper
carries the exact bytes of the child. A kind node with Kubernetes `v1.34.0`
and kubectl `v1.34.3` showed both behaviors. No test in this repository
asserts the text. See
[Kubernetes](kubernetes.md#execution-and-transfer).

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

The grant services add one condition. `Stop` returns
`guest release not confirmed` in these cases:

- A helper attachment ended without its release confirmation; see
  [Guest helper](#guest-helper).
- A watcher ended without a confirmed disposal.
- A transfer ended without a confirmed disposal of its stage.

`Stop` also fails when it cannot remove the helper binary.

The Runner then sets the isolation status to `blocked_isolation` and does not
evaluate the task. A later cleanup retry does not change this; see
[Runner](../../pkg/runner/runner.go).

## In-process client

The [ARIES Hermes plugin](../../pkg/harness/hermes/plugin/__init__.py) runs
inside the Hermes process. It reads the bridge address from
`plugins.entries.aries.settings.grpc_target` in the rendered `config.yaml`.
It opens a plaintext gRPC channel on first use, disables HTTP proxies, and
reuses the channel for commands and typed file calls. The plugin makes no
call to the legacy `Sandbox` service. The environment closes
it during cleanup. No executable is copied into the harness for this
transport.

A command is one `process.Process/Start` call. The plugin passes
`/bin/bash -c SCRIPT`, or `/bin/bash -l -c SCRIPT` when `login` is set. It sets
no `cwd`, `envs` or terminal. So the child runs in the workdir of the grant,
as the execution user of the grant. It waits for the `start` event. Stdin data
then goes as `SendInput` and `CloseStdin`, from a second thread. Thus output
that the child writes before it reads does not block the input. A command
without stdin data starts with `stdin=false` and sends no control. Hermes
drains output through its process handle, which supports cancellation.
Cancellation cancels the `Start` stream only and sends no signal. The plugin
returns stdout followed by stderr when the `end` event and clean RPC completion
arrive. The exit code is the code of the `end` event. A child that a signal
stopped gives 128 and the number of the signal. A transport or backend error
returns 255. The same holds for a stream without `end` and for one output
source above 16 MiB. It also holds for a control error that no `end` event
follows. The plugin does not start a command again when a stream breaks. A
positive timeout of the command goes to the bridge as `connect-timeout-ms`;
see [Limits](#limits).

For typed file calls, the plugin sends `filesystem.Filesystem/Stat`,
`FileTransfer/ReadFile` and `FileTransfer/WriteFiles` directly. It sends no
`authorization` header, so each call runs as the execution user of the grant.
A stat of one call is `Stat`. A read for a probe of Hermes is `ReadFile` with
a byte range. The probes take 1000 bytes, 4096 bytes, or 3 bytes for a byte
order mark. A complete read is `ReadFile` of the whole file. A write is
`WriteFiles` with its header, its chunks of 64 KiB and its end frame. The
plugin refuses a relative path before the call, as the legacy service did.

The plugin computes the line window of `read_file` itself. There is no
`ReadLines` on the grant services. The plugin reads the whole file as a
stream and keeps one chunk in memory. For the same file and the same
arguments, the window equals the window of the legacy `ReadLines`. The window
holds the lines `offset` to `offset + limit - 1`. The body of each line is
cut at `4 * max_line_length + 1` bytes. The newline of the line follows the
body. `total_lines` is the count of newlines. `more` is true when the file
has `offset + limit` lines or more. `ends_with_newline` is true when the last
byte is a newline. The window of a file of 64 MiB costs 496 ms on Docker; see
[Limits](#limits). The stream is cancelled when the call ends.

A status of `NOT_FOUND`, `PERMISSION_DENIED`, `INVALID_ARGUMENT`,
`RESOURCE_EXHAUSTED`, or `FAILED_PRECONDITION` maps to file status 1, 2, 3, 4,
or 5, respectively. Two statuses are answers. `NOT_FOUND` on a stat is
`exists=false` with status 0. `OUT_OF_RANGE` on a ranged read is an empty
read. Each other status gives 255 and the text of the bridge. That includes
`UNIMPLEMENTED` with reason `UNSUPPORTED`. Hermes reports these failures as
tool errors, not as a shell fallback. Each file call has a deadline of three
times the Hermes terminal timeout (540 s with the default 180 s). If it
expires, Hermes reports a `timed out after <N>s` tool error, and the plugin
cancels the stream. One file call starts one helper in the sandbox, but
Hermes gives each shell command only the terminal timeout.

The plugin reads the id of the running Hermes tool call from its context
variable and sends it as gRPC metadata `aries-tool-call-id` on each call.
There is no id outside a tool call. The bridge accepts one value of at most
128 bytes, made of `A-Z`, `a-z`, `0-9`, `.`, `_`, `:`, and `-`. It refuses
other values with `INVALID_ARGUMENT` before the call reaches the sandbox.
Every service of the listener applies this rule.

## Evidence

The gRPC transport writes `tool-calls.jsonl` with the same rules as SSH,
through the shared [audit writer](../../pkg/bridge/internal/bridgekit/audit.go);
see [bridge evidence](../run-results.md#bridge-evidence). The
[gRPC records](../../pkg/bridge/grpc/audit.go) have these differences:

- For `Sandbox`, `operation_class` is an [E2B operation class](#e2b-operation-classes):
  `exec`, `stat`, `read` or `write`. The Hermes plugin sends no call to this
  service. A grant service records the name of its method as
  `operation_class`, such as `Start`, `Stat`, `ReadFile` or `WriteFiles`. The
  record has no path, no byte count and no request content.
  `ProcessExit` is a separate record for an
  observed exit. The records of `Start`, `Connect`, `ProcessExit` and the
  process controls hold the guest `pid`. A process input record counts the
  submitted bytes and sets `stdin_encoding` to `omitted`. The count does not
  prove delivery. Terminal output counts toward `stdout_bytes`.
- An `Exec` record has `path` `/bin/bash`, the exact `argv`, the script as
  `command`, and the SHA-256 of the script as `command_hash`. For a PTY,
  `stdout_bytes` counts all merged terminal output. A failed or canceled Exec
  has exit code -1 in the audit; it has no exit code on the wire. A Hermes
  command makes no `Exec` record. Its `Start` record holds the operation, the
  tool call id and the guest `pid`. The `ProcessExit` record holds these
  fields, the byte counts and the exit code. No record holds command text.
- A file call has no exit code, so its record has exit code -1 and an empty
  `command_hash`. `status` is `completed`, `failed`, `canceled`, or `rejected`.
  A call of a grant service has the same statuses and also exit code -1.
- **Legacy `Sandbox` file calls only.** `WriteFile` content follows the stdin
  rules: printable UTF-8 is inline as `stdin`, and binary content is a
  `binary-omitted` marker. `ReadFile` and `ReadLines` record the path and the
  bytes sent as `stdout_bytes`, never the content. Both are a `read`; the read
  window tells them apart. A `ReadFile` with a limit records `max_bytes`, and
  a whole-file read records no window. A `ReadLines` records `first_line`,
  `max_lines`, and `max_line_bytes` when it is not zero. It records
  `total_lines` (also 0 for an empty file) only when it returned a summary.
  `sha256` is the hex digest of the content that a completed file call moved.
  `truncated` is set when a `ReadFile` range ends before the end of the file,
  and when `ReadLines` has more lines.
- **Different:** a file call of Hermes is a record of a grant service. It holds
  the method, the tool call id, the status and the duration. It holds no path,
  no byte count, no digest, no content and no window. The legacy records held
  the path, the byte counts, the digest and the window. The tools test proves
  the large file with its probe and with the digest of the sandbox file.
- `tool_call_id` is the `aries-tool-call-id` metadata of the call, also on a
  refused call. A call without the metadata has no `tool_call_id`. A call
  refused for a bad id has none either.
- gRPC records have no `request_type` or `want_reply`. Those fields are SSH only.

`grpc_raw.log` is opt-in through `bridge.retain_raw_log` and has mode 0600. Each
call is one record between `--- ARIES GRPC CALL BEGIN ---` and
`--- ARIES GRPC CALL END ---`. The fixed-order `key=value` lines are
`sequence`, `sandbox_id`, `timestamp`, `operation_class`, `status`, `run_id`,
`task_id`, `container_id`, `path`, `login`, `script`, `stdin_bytes`, `stdin`,
`read_bytes`, and `sha256`, with the escapes of `ssh_raw.log`. For a call of
the legacy `Sandbox` service, the log keeps the `Exec` script and stdin. It
also keeps the `WriteFile` content, or the size note above 16 MiB. A legacy
read keeps
only its path, byte count, and digest. The commands and the file calls of the
Hermes plugin are entries of a grant service. Such an entry has only the
identity and label fields: it has no script, stdin, path or content. So the
log holds no script, no input and no written content of Hermes. The log never
holds output or read content.

The limits of the audit are in [Limits](#limits): 16 MiB of retained input for
one call, and 256 MiB for one sandbox session. A record of a grant service
retains no input, so only the second limit applies to it.

### E2B operation classes

Each legacy `Sandbox` record names the E2B operation of its call in
`operation_class`. The mapping is one-to-one. A record of a grant service
names its own method.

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
([source](https://github.com/e2b-dev/runtime/blob/17530141eaf09b873dd3fe0707398891fb44c063/packages/envd/internal/services/process/handler/handler.go#L677-L684)).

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
| Wire | Connect protocol with the JSON codec; HTTP for file content | Native gRPC with binary protobuf; no Connect, gRPC-Web or HTTP route |
| Commands | Long-lived processes with streamed events, PTY, signals, and reattach | `Process` on Docker and Kubernetes: the same events, PTY, signals and reattach. Legacy `Exec`: one stream for each command, no targeted signal or reattach |
| Caller controls | Command, arguments, environment, directory, user | `Process`: command, arguments, environment and directory, with one user for each grant. Legacy `Exec`: script, stdin, login, and optional PTY; the bridge sets the workdir and passes no environment |
| File calls | `Stat`, `ListDir`, `MakeDir`, `Move`, `Remove`, watch, and `/files` | `Filesystem` and `FileTransfer` on Docker and Kubernetes: the same calls with typed transfers. The Hermes plugin uses `Stat`, `ReadFile` and `WriteFiles`. Legacy `Sandbox`: `Stat`, `ReadFile`, `ReadLines`, and `WriteFile`, with no caller in Hermes |
| File content | Separate HTTP route, whole file, `Range` supported | `FileTransfer.ReadFile`: one byte range in 64 KiB chunks. The Hermes plugin reads the whole file for a line window. Legacy `ReadFile`: the first `max_bytes` bytes or the whole file |
| Write | Truncates in place; no size check | `WriteFiles`: exact size, staged file and rename, one file at a time. Legacy `WriteFile`: the same for one file |
| Missing path | An error | `Filesystem.Stat`: `NOT_FOUND`. Legacy `Stat`: `exists=false`, with status OK |
| Identity | Access token or signed URL; `Authorization: Basic` selects a guest account | No credential. `Authorization: Basic` must be absent or name the user of the grant |
| Revocation | None for one session; access ends with the sandbox | Every call is refused with `UNAVAILABLE`, handlers are joined, and the audit is sealed before evaluation |
| Timeouts | A request header can limit a process; closing the stream does not stop it | No server deadline. The Hermes plugin passes the timeout of each command as `connect-timeout-ms` on `Process.Start`, and that timer stops the child. The plugin sets file-call deadlines |
| Output limits | No byte limit found | Legacy `Exec`: 16 MiB for each of stdout and stderr. A Hermes command on `Process`: 16 MiB for each output source, in the plugin. Every service: 64 MiB for a message |
| Evidence | Operational log for E2B; no tool-call format | `tool-calls.jsonl` for each sandbox call, and an optional raw log |
| Sandbox runtime | Firecracker microVM | Docker or Kubernetes container |

### Common to both

- A typed call for each file operation. Stat, read, and write are separate
  from command execution.
- The `Process` service takes an executable and an argument vector, as E2B
  does. The Hermes plugin runs `/bin/bash -c SCRIPT` through `Start` and adds
  `-l` only when `login` is set. The legacy `Exec` does the same.
- Stdout and stderr are separate. A non-zero exit code is a result, not a
  transport error.
- A write creates the missing parent directories.
- An observer that goes away does not stop the process. A canceled legacy
  `Exec` call can leave its command running in the sandbox. The timer of
  `connect-timeout-ms` still stops a child of the Hermes plugin.
- A protobuf schema defines the calls. The codec is a free choice.

### Different on purpose, and why

- **No daemon in the task container.** The bridge is outside the sandbox. It
  owns the access to the sandbox, so it can revoke the access before
  evaluation; see
  [lifecycle](../design/bridge.md#lifecycle-cancellation-and-failure).
- **ARIES messages for the transfers.** `aries.sandbox.v1.FileTransfer` is an
  ARIES extension, because E2B moves file content over HTTP. The stat and the
  commands of Hermes use the E2B schemas of `Filesystem` and `Process`. The
  four file procedures of the legacy `Sandbox` service use ARIES messages.
  They have no caller in Hermes; see [supported](../supported.md) and
  [deployment](../design/deployment.md).
- **One user for each grant.** E2B selects any guest account for a call. ARIES
  binds the execution user at registration and refuses another selection.
- **A narrow legacy request.** `Exec` carries only the fields that ARIES
  honours. It has no directory, environment, or reattach.
- **No authentication, but revocation for each session.** The research network
  is trusted. Isolation comes from the exact sandbox binding and from
  revocation before evaluation; see
  [control and native protocols](../design/bridge.md#control-and-native-protocols).
- **Atomic write.** A reader sees the old file or the new one. The grant
  services write as the execution user. A legacy typed write reaches only what
  the execution user can write; see
  [transports](../design/bridge.md#transports).
- **No line read on the wire.** E2B has no call that reads lines, and the
  grant services have none. The plugin of Hermes reads the whole file for the
  window; see the cost in [Limits](#limits).
- **Bounded streaming output for legacy `Exec` only.** Each source and chunk
  has a bound. `Process` has no bound at the bridge; the plugin of Hermes
  limits each source; see [Limits](#limits).
- **No server deadline.** The harness owns the timeout and passes it as
  `connect-timeout-ms`; see [In-process client](#in-process-client).
  `connect-timeout-ms` is optional for other callers.
- **Evidence for each call.** Each sandbox call has a record with `sandbox_id`
  and a sequence number; see
  [evidence](../design/bridge.md#evidence-and-substitution).
- **Confirmed release.** Release must confirm the loss of guest control and
  the disposal of each watcher and transfer stage. An unconfirmed release
  blocks evaluation.

## Tests

`make test` runs the unit tests. `make integration` runs the tests with the
build tag `integration`; they need Docker and the bridge image.

**Schemas and wire contract, with no sandbox.**
[`TestUpstreamDescriptors`](../../pkg/bridge/grpc/e2b/descriptors_test.go)
compares the two schemas with the pinned upstream descriptors. The
[wire tests](../../pkg/bridge/grpc/e2b/wire_test.go) (`TestUpstreamWire`,
`TestTransferWire`) call all 17 upstream paths and the 3 transfer paths on a
local fixture. They prove message exchanges, not sandbox behavior.

**Handlers with a test backend, with no sandbox.**

- The [grant tests](../../pkg/bridge/grpc/e2b_test.go) cover the grant
  services. `TestE2BGrantRoutes` checks the `UNSUPPORTED` detail of all 20
  handlers for a backend without the guest seam, with one rejected record for
  each call. The same test covers a backend that reports `kubernetes` and has
  the seam: a failed placement refuses each call that needs the helper with
  `guest-placement`, the grant attempts one placement, and no refused call
  runs a command.
  `TestE2BGuestDidNotStart` lets the helper exit with 126 and with 127, with
  and without the text of a runtime on stdout. `Start`, the filesystem call,
  the watch calls and the three transfers then refuse with `guest-placement`
  before any event, the records say `rejected`, and the release is confirmed.
  `TestE2BGuestLaunchLost` is the control. Exit 1 with no transport error,
  which is how kubectl reports its own failure, and exit 127 with a transport
  error keep `UNAVAILABLE` for `Start`, the watch calls and the transfers,
  `INTERNAL` for the filesystem call, status `failed` in each record, and an
  unconfirmed release.
  [`TestProcessTerminalOnAGuestBackend`](../../pkg/bridge/grpc/process_test.go)
  starts a process with a terminal on that backend: the request is not
  refused in mode `pty`, and the command of the helper carries the execution
  user and no PTY.
  [`TestSupportsGuestFollowsTheSeam`](../../pkg/bridge/target/target_test.go)
  covers the gate and the single placement of a grant.
  `TestE2BGuestIdentity`, `TestE2BMissingHome` and `TestE2BRootIdentity` check
  user selection and the identity rules. `TestE2BAdmissionFailures`,
  `TestE2BReleaseJoinsActiveCall` and `TestE2BPartialRegistration` check
  admission, release and a failed registration.
- The [admission tests](../../pkg/bridge/grpc/admission_test.go) and
  [server tests](../../pkg/bridge/grpc/bridge_test.go) cover the legacy
  `Exec`: revocation, an audit failure, the tool call ID and the input limits.
- The [process tests](../../pkg/bridge/grpc/process_test.go) cover staging,
  launch settings, observers, grant isolation, reused selectors, a lost
  attachment, canceled input and a slow observer.
  `TestProcessBadRecordAfterStart` shows that the drop of a line that is not a
  record ends at the first record: a bad line after it is a lost attachment.
- The [filesystem tests](../../pkg/bridge/grpc/filesystem_test.go) cover
  entries and both watch models, with terminal, loss and release cases.
- The [transfer tests](../../pkg/bridge/grpc/transfer_test.go) cover split
  frames, truncated disposal, each loss case, lost replies, aliases, a changed
  destination and a replaced stage.
- The [file tests](../../pkg/bridge/grpc/files_test.go) and
  [client tests](../../pkg/bridge/grpc/client_test.go) use a fake executor
  for the legacy file procedures and the generated stub.
- [`TestGuestIdentityResolvesConfiguredHome`](../../pkg/bridge/target/target_test.go)
  covers the identity lookup.
- The [helper tests](../../internal/guestfs/files_linux_test.go) and
  [watch tests](../../internal/guestfs/watch_linux_test.go) run the helper
  logic in a temporary directory. `TestWatchOverflow` causes a real inotify
  queue overflow when the limit of the system permits it.

**Docker.** The integration tests use a local container.

- The [process tests](../../pkg/bridge/grpc/process_integration_test.go)
  `TestDockerProcessClient` uses the generated client. It covers a failed
  launch, detach and reattach, the child timeout and exit retention. It also
  shows a live child that survives release without the helper binary.
  `TestDockerProcessDescendant` covers a descendant that keeps the output
  open. `TestDockerGuestRelease` shows that the guest parent stays alive and
  drains output after an orderly release and after an attachment loss.
- The [control tests](../../pkg/bridge/grpc/controls_integration_test.go)
  cover PTY, the terminal tail, input and streams. They also cover a blocked
  input write with a signal or a release, and a child timeout that fires
  while a control reply stalls.
- [`TestDockerFilesystem`](../../pkg/bridge/grpc/filesystem_integration_test.go)
  uses a non-root grant.
- [`TestDockerHelperThatDoesNotStart`](../../pkg/bridge/grpc/process_integration_test.go)
  makes the placed helper unusable in a real container: first without the
  executable bit, then absent. `Start`, the filesystem call, the watch calls
  and the three transfers refuse with `guest-placement`, and the release is
  confirmed.
- The [transfer tests](../../pkg/bridge/grpc/transfer_integration_test.go)
  cover transfers and a failed stage removal. They also show the mode rule on
  the real helper. A new file has `0644`. A replaced file keeps `0640`, and
  one with its setuid bit keeps `4640`. The destination of `Compose` follows
  the same rule on the real helper.
- [`TestStageGuestNamesOnlyARefusalOfTheSandbox`](../../pkg/deployment/docker/docker_test.go)
  sends the answers of a daemon to the Docker placement: only a refusal of
  the container is a placement refusal. It uses a local HTTP server, not the
  Docker daemon.
- [`TestDockerExecThatCannotStart`](../../pkg/deployment/docker/lifecycle_integration_test.go)
  starts an exec that cannot start in a real container: the file is absent,
  is not executable, or is on a mount without execution. Docker answers with
  exit 127 or 126 and no transport error. The text of the runtime is on
  stdout.
- `TestExecStreamReportsAStartFailure` in
  [stream_test.go](../../pkg/deployment/docker/stream_test.go) pins the same
  answer on the test client of the daemon.
- [`TestDockerExecStream`](../../pkg/bridge/grpc/exec_integration_test.go)
  covers the legacy `Exec`. It also holds two facts of its command path. A
  half-close at once ends stdin. A child that SIGKILL stops gives exit code 137.
- [`TestDockerLegacyAndGrantFileCalls`](../../pkg/bridge/grpc/file_calls_integration_test.go)
  runs the legacy file calls and the grant file calls on the same files, with
  a non-root grant. It pins `Different:` items of [Limits](#limits).
  The items come from the user, the mount type, a link and a FIFO. They also
  come from a failed write and a path below a file. It also shows that both
  writes give a new file `0644`. A replaced file keeps its setuid bit. The
  legacy half goes when the legacy service goes.

The packaged bridge image has its own tests.

- The [managed E2B tests](../../pkg/bridge/managed_e2b_integration_test.go)
  `TestManagedE2BAlignment`, `TestManagedE2BRelease`, `TestManagedE2BWatchLoss`
  and `TestManagedE2BEarlyReturn` run process, filesystem and transfer behavior
  with generated clients, then release.
- [`TestManagedE2BRoutes`](../../pkg/bridge/managed_routes_integration_test.go)
  sends the 20 paths from the pinned descriptor set and requires one rejected
  record for each.
- The [managed tests](../../pkg/bridge/managed_integration_test.go) and
  [managed Exec tests](../../pkg/bridge/managed_exec_integration_test.go)
  run the legacy `Exec` through the real bridge image. They cover a
  connection loss, two live streams at release, and a bridge crash.
- The [Hermes tools test](../../pkg/harness/hermes/tools_integration_test.go)
  runs real Hermes tools over the transport. It also pins the command path of
  the plugin on the real bridge. A command without stdin data ends at once.
  Stdin data follows the `start` event. A child that a signal stops gives the
  exit code of the runtime. The output limit fails the command. A background
  child does not hold the `end` event. Its audit holds no record of the legacy
  `Sandbox` service.
- [`TestPluginLineWindowEqualsLegacyReadLinesOnDocker`](../../pkg/harness/hermes/tools_integration_test.go)
  in the same file is the control of the line window. On the real bridge, the
  legacy `ReadLines` and the window of the plugin run on the same files.
  There are 15 files and 10 arguments for each file. The windows are equal:
  150 of 150. The same run prints the cost of the window for 1 MiB and 64 MiB.
  It also shows that a read which a deadline ends is recorded `canceled`.
- The [plugin checks](../../pkg/harness/hermes/testdata/plugin_check.py) use a
  fake gRPC server in the ARIES Hermes image. They cover the command path, the
  file operations, and the records of each call. The fake serves `Filesystem`
  and `FileTransfer` and refuses each legacy procedure; a call to the legacy
  service fails the check. The line window is compared with a plain reference
  of the legacy rule. `read_file` is compared with stock Hermes on the same
  files. A line of three chunks of 64 KiB proves the clamp of a line across
  a chunk boundary.
- [`TestRunnerIsolationFailureNeverEvaluatesEvenAfterCleanupRetry`](../../pkg/runner/runner_test.go)
  shows that a failed bridge stop blocks evaluation.

**Kubernetes.** The [live qualification driver](../../pkg/bridge/testdata/b7/README.md)
ran the grant services and the legacy `Sandbox` service on a live cluster.
The run was at commit `d4dec621`, and no phase ran a second time. The cluster
was one kind node with Kubernetes `v1.34.0`, kubectl `v1.34.3`,
`containerd 2.1.3` and `Cilium 1.19.2`. Its 12 phases of 12 passed. The
[guest tests](../../pkg/deployment/kubernetes/guest_test.go) cover the
placement, the self-check and the removal with a fake `kubectl`.
`TestStageGuestNamesEachRefusedDirectory` and
`TestStageGuestNamesOnlyAnAnswerOfTheSandbox` pin which failures are a refusal
of the sandbox. `TestStageGuestCountsItsCalls` counts the `kubectl` calls of
the two longest placements: 16 and 13. `TestExecStreamProtocolKeepsFlagsInputAndExitCode` in
[exec_stream_test.go](../../pkg/deployment/kubernetes/exec_stream_test.go)
pins the argv of the helper stream: `-i`, no `-t`, and `setpriv` for the
execution user. `TestKubectlReportsAnExecThatCannotStart` in the same file
runs the remote argv on the host through a stand-in for kubectl: an absent
file gives 127, and a file that is not executable or an absent workdir gives
126. `TestE2BRootIdentity` proves the `0:0` identity rule with a
backend that reports `kubernetes`. The
[Kubernetes tests](../../pkg/deployment/kubernetes/kubernetes_test.go) and
[file tests](../../pkg/deployment/kubernetes/files_test.go) cover the legacy
`Exec` and the file procedures with a fake `kubectl`. Before the guest path,
a kind node with Kubernetes `v1.34.0` and kubectl `v1.34.3` confirmed the
identity checks on a live cluster. There, a call with a matching identity
returned `UNSUPPORTED`, and a call with a conflicting identity returned
`PERMISSION_DENIED`.

The run at `d4dec621` gave these results for the guest path:

- The helper went to the first directory that took it, in the order `/`,
  `$HOME`, `/tmp`. That was `/` in a root image, and `/tmp` in an image that
  runs as `1000:1000`. A pod with a read-only root and `noexec` mounts
  refused all three directories. The refusal took 12 `kubectl` calls and 2.2
  seconds. The bound is 20 seconds. The placement in the sandbox took 3
  calls and 0.6 seconds.
- The helper ran as the execution user `1000` through `setpriv` in a root
  image. In an image that runs as `1000:1000`, `setpriv` could not change to
  the execution user `33:33`. kubectl reported 127, and the ten calls refused
  with `guest-placement`.
- A terminal through `kubectl exec` started at 24 rows and 80 columns and
  resized to 40 rows and 100 columns. Pipes and the terminal carried the exact
  bytes of the child, with no exit text of kubectl.
- The kubelet closed the stdin of the container when the bridge closed the
  stdin of kubectl. A grant with four live helper attachments released in 0.5
  seconds. The child that waited for input read the end of its input. Each
  other grant with the helper released in 0.6 seconds or less. It left no
  helper file, helper process or transfer stage.
- kubectl reported 126 for a helper file without the executable bit. It
  reported 126 for a file on a `noexec` mount, and 127 for an absent file.
  The bridge refused each call with mode `guest-placement` before any event,
  recorded `rejected`, and kept the release confirmed.
- A helper attachment that was cut gave `guest attachment lost`. The release
  then stayed unconfirmed with `guest release not confirmed`.

**Not verified:**

- On Kubernetes, ordered data through `StreamInput`. The live run sent
  refused calls only.
- On Kubernetes, these cases also did not run. The tests of this repository
  cover them on Docker and with a test backend:
  - `environment` and `cwd` on `Start`; `connect-timeout-ms`;
    `keepalive-ping-interval`;
  - a repeated `MakeDir`; `MakeDir` on a file; a repeated `Remove`;
  - metadata on a transfer; an open descriptor on a replaced file; a compose
    to a destination alias; `virtual-file` on the two write methods.
- Watch events other than creation on Kubernetes. The polled watcher
  reported `WRITE` events on the node. They were not compared.
- On Kubernetes, a task image without `setpriv` for a non-root execution
  user. The live image had `setpriv`, which could not change the user. No test
  models an absent `setpriv`.
- `RESOURCE_EXHAUSTED` for a full disk in the sandbox. No test fills a disk.
- A watch on a network mount, and a kernel queue overflow in the sandbox under
  load.
- A transfer that races a concurrent change of the same paths.
- The exit of a child after release. No test observes it, and release does not
  wait for it.
