# Freight syscall evidence in shadow mode

E2.1 uses an opt-in guest tracer for the pinned Harbor Freight replay. It
does not publish, restore, discard, or release a snapshot or change the
stock writer. The receipts cannot authorize reuse. The first version
has no positive candidate class. Background progress and observers
outside the process tree are not bounded.

The separate [disposable release-pin comparison](freight-release-pin.md) uses
one retrospective nomination. Do not combine its release control with this tracer.
The [live checkpoint comparison](freight-live-boundary.md) is a separate
stock-only overlay. It cannot select release without a save.

## Build and stage on a disposable clone

Use ARIES `e4b4a5c9362cfdcceb04fc000df314df2b947e0c` for the stock replay
runner. Apply the adapter only in a separate build directory:

```sh
test "$(git rev-parse HEAD)" = e4b4a5c9362cfdcceb04fc000df314df2b947e0c &&
  git diff --quiet HEAD -- cmd/aries-agentenv-replay &&
  git apply --unidiff-zero "$KIT/freight.patch" || exit 1
cp "$KIT/freight_trace.go.in" cmd/aries-agentenv-replay/freight_trace.go
cp "$KIT/freight_trace_test.go.in" cmd/aries-agentenv-replay/freight_trace_test.go
go test ./cmd/aries-agentenv-replay
go build -trimpath -o "$OUT/aries-freight-shadow" ./cmd/aries-agentenv-replay
```

Set `KIT` to this revision's `scripts/snapshot-trace` directory. Set
`OUT` to a private build output directory. Build both guest executables
for the guest architecture; do not use the host's installed strace.
Fetch the [strace 6.8 release archive][strace] and `.asc`. Verify the
release signature with the trusted maintainer key and check the archive
digest before building:

```sh
printf '%s  %s\n' ba6950a96824cdf93a584fa04f0a733896d2a6bc5f0ad9ffe505d9b41e970149 \
  strace-6.8.tar.xz | sha256sum -c -
tar -xf strace-6.8.tar.xz
(
  cd strace-6.8
  LDFLAGS=-static ./configure --disable-mpers --without-libunwind --without-libdw --disable-gcc-Werror
  make -C src -j4
)
cc -O2 -std=c11 -Wall -Wextra -Werror -static "$KIT/guest-trace.c" -o "$OUT/guest-trace"
cp strace-6.8/src/strace "$OUT/strace"
sha256sum "$OUT/guest-trace" "$OUT/strace" "$OUT/aries-freight-shadow"
```

Record the compiler, kernel, executable architecture and digests.
Use a fresh, root-owned `/run/<attempt>` in the **outer guest**. Use
private mode `0700`, a bounded tmpfs, and a `calls` subdirectory. Do not
mount it into the workload or companion. Put `guest-trace` and `strace`
in the attempt root. Check the guest digests against the build pins.
Verify that `strace -V` reports 6.8. Use enough space for the two files
per call, each capped at 8 MiB, plus binaries and receipts. Do not
change ptrace policy or raise the workload's privileges to make the
trace work. Record unsupported placement as unavailable.
Collector profile `e2.1-strace-6.8-v3` fixes `-f -I 2 -ttt -yy -s 0 -e trace=all`,
the syscall limit and a single root attach. Do not substitute tracer
flags or treat a matching version string as a binary pin.

## Operator command

Keep the stock preparation, source pins, source waits, event-feed,
observer settings and artifact oracle. Verify the guest ID, restored
template ID, boot ID, plus both current `runc state` and process
identities. Bind the generation to the actual restored template ID,
not a counter or the source handle ledger. Generate a fresh binding
with `openssl rand -hex 32`. Use a new root and private outputs per
attempt. Use the existing stock launcher to supply its URL, credential
and arguments. For example, use this private `STOCK_REPLAY_BINARY`
shim with `run-pilot.py`; the stock launcher retains its original
arguments and captures the replay log:

```sh
#!/bin/sh
exec "$FREIGHT_SHADOW_RUNNER" \
  -shadow-trace-root "$E2_GUEST_ROOT" \
  -shadow-generation "$E2_GENERATION" -shadow-binding "$E2_BINDING" "$@"
```

Do not pass checkpoint flags. Arm instrumentation only on a separately
approved clone, never on stock qualification. For a paired sham, stage
the same fixture files but run the same runner without the three flags
or the shim. Preflight and copy operations must not enter the timed path.
Keep original `events.jsonl`, the artifact check and teardown evidence.
The stock launcher deletes the VM during cleanup. Recover the numeric
call directories with a private out-of-band copy **before** deletion,
after normal replay and the existing final artifact check. Do not wait
for a trace on the tool reply path. Preserve a missing or in-progress
call as unknown. Confirm the tracer left no processes after its lease.
Keep raw traces on the worker: even with string data suppressed,
decoded paths and syscall arguments can contain private information.

Run the offline classifier with the verified IDs and recovered `calls`
directory. It reads files and writes receipts to stdout:

```sh
umask 077
python3 -B "$KIT/classify.py" "$RUN/events.jsonl" "$RECOVERED_CALLS" \
  "$E2_SANDBOX" "$E2_GENERATION" "$E2_BINDING" \
  --identity-evidence "$RUN/identity.json" >"$RUN/shadow-receipts.jsonl"
```

The default classifier checks the pinned source hashes and the exact 15
Freight call IDs and group assignments. `--fixture` is a separate mode; it
requires a `fixture` event configuration and no Freight source receipt.
Do not use a fixture result as a Freight run.

Make `identity.json` independently of the runner flags. Before the first
dispatch and after trace recovery, collect the actual provider sandbox
and template IDs, the boot ID from that live guest, and the SHA-256 of
both staged guest executables. Use one host `CLOCK_MONOTONIC` for the
brackets and the replay. Record `before.host_ns` after all preflight
checks. Record `after.host_ns` before the final identity probes.
Keep both receipts on the worker. Use this shape:

```text
binding: this attempt's nonce
expected_binaries: {strace_sha256, launcher_sha256} from the build pins
before: {host_ns, sandbox_id, template_id, boot_id, strace_sha256, launcher_sha256}
after:  {host_ns, sandbox_id, template_id, boot_id, strace_sha256, launcher_sha256}
```

Do not copy the supplied IDs into these fields. Compare the independent
observations with the boot ID read by the observer and the requested
identity. Omit `--identity-evidence` if receipts are missing; the result
reports `unavailable`. Matching receipts establish only the observed
binding and staged binary pins. They do not attest a whole guest or
prove that every syscall was traced. Do not put credentials or tool
output in this file.

## Trace scope and limits

The envd request still carries the original timeout, stdin setting, and
argument vector. The opt-in launcher replaces itself with that vector
(`runc exec … /bin/bash …` for Freight). It waits at most 500 ms for the
tracer startup handshake. The detached supervisor closes its copy of
every tool descriptor. The original process, not the tracer, reports
the exit status to envd. Startup failure does not retry the tool. The
named Yama `PR_SET_PTRACER` option may be unavailable. The launcher
records its errno. For `EINVAL` or `ENOSYS`, it can try normal attach
without changing kernel policy. Other errors do not start the tracer.
Never infer attach permission from a missing Yama sysctl.

The observer arms only when the exact root attach line and the kernel's
`TracerPid` name the expected root and tracer before the deadline.
If attach is denied, unconfirmed, or times out, the original command
runs once, without qualified trace evidence. Do not retry, change
policy, or use a parent-driven tracer instead. That changes the process
that reports the tool exit and can retain descendants on the reply path.
The operator must qualify normal attach on the disposable guest before
tracing any Freight call.

The observer detaches after 50,000 syscalls or a 30-second lease. It does not
send a signal to the tool or its descendants. The kernel releases
ptrace stops on tracer death; review diagnostic and native lifetime
receipts before counting a run. Inconclusive startup, clipping, detach,
unavailable syscall return, unsupported trace format, PID ambiguity or
lost descendant exit is a coverage gap, not a clean trace.
The first diagnostic attach must identify the reported root PID.
The v3 observer receipt must also report a matching kernel attach.
Use the v3 scorer with a v3 launcher. The pinned strace and replay
runner need no rebuild for this collector profile change. Retain v2
results as historical evidence, not v3 qualification.
The initial exec must not precede the arm timestamp on the same guest
clock, apart from the trace's one-microsecond resolution. A clock
conflict stays unknown. An exit more than one microsecond before the
same root's exec makes its status comparison and elapsed time unknown.
Do not infer an elapsed time from any negative interval. Keep raw guest
stamps and separate host reply timing. Do not sort concurrent PIDs by
guest timestamp to validate their lifetimes. A received log with exec
and exit cannot prove there are no gaps or filters between those events.
A signal is not a numeric exit match. A missing result cannot match a signal.

Record the first and last guest trace timestamps, initial exec, root
exit and post-root descendant observations. The trace includes runc
and observable descendants; it does not separate all runc effects
from workload effects or guarantee that `runc exec` preserves
namespace and lifetime behavior under ptrace. The event-feed is
outside the lineage even though it shares the guest network. It
can continue outside a tool boundary. Inherited descriptors are not
enumerated. Decoded `-yy` objects help interpret observed reads and
writes, but do not prove file type or observer absence. Trace silence
cannot exclude user-space writes to shared mappings, in-kernel async
effects, external writers, or unobserved notifications.

Receipts preserve possible writes and metadata changes, pipe
consumption, path reads with unresolved observers, IPC, shared
mappings, asynchronous IO and unsupported operations. The first
unresolved reason stays with this generation for later groups. A new
generation requires a separate verified attempt. An incomplete trace
can still show an effect. An attempted syscall is not proof that an effect
occurred. A short trace without a known effect remains
unknown. A surviving process, unresolved pause permission, or the
live event-feed always precludes a release.

Measure tool dispatch to **first reply** and passive guest stream
completion separately. Pending work comes from live host receipts.
Dispatch, reply and passive completion must have the same nonempty
call ID. Leave missing or mismatched completions pending.
For example, untraced Freight stock02 call 12 at step 17 returned
running. Its stream returned exit 0 another 1.730231111 s later,
before dispatch 13. Do not replace the first reply with the final
exit, treat the earlier interval as quiescent, or reuse these times
as expected values for other attempts. The verified Freight artifact
does not establish strict transcript fidelity. Preserve source
comparison and actual output hashes in the original event log.

The receipts give tracer CPU, supervisor CPU, separate maximum RSS
samples, trace bytes, diagnostic bytes and the startup and lease
times. Do not add peak RSS values or claim they measure total guest
memory. Guest timestamps and host monotonic timestamps have different
origins. Pair elapsed cost with the staged but untraced sham. Compare
first replies, eventual completions, waits, output and artifact
results. Include the matched observer's CPU and memory if those
measurements are available; do not treat an unavailable value as zero.

Before a Freight trace run, qualify both arms on disposable guest
fixtures. Check repeated fork/exec/exit, a child that stays active
after the reply, an ordinary read with a live inotify observer, a pipe
read, an unsynced write, a local daemon request, timeout or cancellation,
and deliberate trace loss. Require identical command arguments,
working directory, binary output and exit on the matched fixtures.
Confirm that the detector records each unresolved path without changing
command deadlines or stopping survivors. Run local fixtures with
`STRACE_FIXTURE=/absolute/path/to/strace python3 -B "$KIT/test_trace.py"`.
Set `E2_TEST_FULL_LEASE=1` to run the 30-second detach control too.
Offline inputs must be regular files. The classifier does not follow
symlinks in recovered call directories. It limits raw trace and
diagnostic files to 8 MiB each, each host event to 8 MiB, the host
event log to 64 MiB, and each identity or observer receipt to 4 KiB.
Classification output does not contain raw paths, payloads or diagnostics.
These controls do not score E2.2.

[strace]: https://github.com/strace/strace/releases/tag/v6.8
