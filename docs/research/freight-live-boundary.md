# Freight live trace at the checkpoint boundary

This comparison uses native stock checkpoints in both arms. The live trace
arm records a shadow decision and cannot request release without a save.
There is no change to the source recording or the fixed-skip pilot.

## Build

Use a clean stock ARIES checkout at `e4b4a5c9362cfdcceb04fc000df314df2b947e0c`.
Set `KIT` to this revision's `scripts/snapshot-trace` directory. Apply the
unchanged `145d360` pilot overlay, then the live delta. Do not apply the
older `freight.patch` shadow overlay.

```sh
git apply --check --unidiff-zero "$KIT/freight-release-pin.patch" &&
  git apply --unidiff-zero "$KIT/freight-release-pin.patch" &&
  git apply --check --unidiff-zero "$KIT/freight-live.patch" &&
  git apply --unidiff-zero "$KIT/freight-live.patch" || exit 1
cp "$KIT"/{classify.py,live_boundary.py,live_native_fixture.py} scripts/zb-trace/stock/
go test -race ./cmd/aries-agentenv-replay ./pkg/replay/harbor
python3 -B -m unittest discover -s scripts/zb-trace/stock
go build -trimpath -o "$OUT/aries-freight-live" ./cmd/aries-agentenv-replay
```

Build the static tools for the guest architecture. For the x86 worker, build
the exporter from the overlay worktree, not the stock checkout:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -o "$OUT/live-export" "$KIT/live-export"
cc -static -std=c11 -O2 -Wall -Wextra -Werror \
  "$KIT/guest-trace.c" -o "$OUT/guest-trace"
```

Run `cc` on the x86 build host or use a pinned x86 cross-compiler. Use the
pinned strace 6.8 build from the [shadow setup](freight-syscall-shadow.md).
Record all three build digests. No guest interpreter is required. Do not
install packages or change guest security.

Stage the same files in both arms under a private root-owned outer tmpfs
`/run/aries-freight-live`. Do not expose it to the workload or event feed.
Use `0700` for the directory and `calls` directory, and `0600` for the empty
`activity` file. Stage `guest-trace`, `strace` and `live-export`.
The host `freight-live-pins.json` maps these three names to their exact
SHA-256 digests. Do not put a credential in the file.

With the operator's stock `aenv` client and ephemeral configuration, collect
the identity and empty capture controls on the disposable guest:

```sh
"$CLI" exec "$VM" /run/aries-freight-live/live-export /run/aries-freight-live
"$CLI" exec "$VM" /run/aries-freight-live/live-export /run/aries-freight-live \
  0000000000000000000000000000000000000000000000000000000000000000
```

Use the second command only before any call directory exists. Require a
matching boot and `observer_drained:true`, `residue_removed:true`, and
`status:"trace_missing"`. If visibility is insufficient, the expected safe
result is `observer_unverified`. Retain the refusal. Do not use Python,
privilege changes, or a weaker process census to override it.

## Native fixture gate

Only the operator runs this control in an approved disposable service.
Use a freshly restored copy of the pinned seed. Keep the workload and feed
idle. Run the following inside the service namespace:

```sh
python3 -B scripts/zb-trace/stock/live_native_fixture.py \
  "$SERVICE_DIRECTORY" "$VM" "$OUTPUT" "$PINS"
```

The fixture first runs an unwrapped control through the same CLI. It then
runs two traced commands with the same original command and arguments.
Stdout must be exactly `original`, stderr exactly `diagnostic`, and the
actual CLI exit `17` in all three cases. Mixed CLI diagnostics make the
stream comparison unavailable. It requires a bounded
terminal trace on both commands, actual stock publication, old VMM exit,
fresh native restore, and rejection of the prior envelope on that restore.
If the CLI does not preserve the actual exit code, the fixture fails.
Use verified launch and `restore_created` identities for cleanup on failure.
This test does not dispatch a Freight tool or produce a workload score.
Qualify killed or still-running observer controls on fixture commands only.

## Full replay

After native fixture review, use the ordinary
[disposable Freight launcher](freight-release-pin.md) with
`--freight-disposable-arm stock --freight-live-trace off` or `on`.
Both require the staged files; pass their host pin document in `PREPARED`.
Use distinct approved service and storage scopes with the same feed and seed.
Do not pass a prefix flag. No trace effect can select `skip`.

The runner gets a fresh nonce before dispatch and retains the real first
reply. Independent VM/template, VMM PID/start ticks and guest boot/binary
identity bracket the export. The stock handle and workload/feed guards
run before native action and recheck progress after the export. A lost,
clipped or unqualified trace is unknown. After verified drain, current
ownership and permission to pause, stock publishes. Known progress keeps
the guest live. Unverified drain or tool/VM binding stops without publishing.
If the next modeled request is already due, keep the current guest live.

The supervisor waits for the exact tracer child. A separate real parent
waits for the supervisor and seals its own status record. The independent
export takes an exclusive activity lock and checks for the staged executable
inodes before reading the bounded files. A restricted procfs mount, an
unreadable process executable, or an ambiguous live task fails the drain
check. A sealed receipt cannot override that failure.

The exporter writes one control record of at most 16 KiB and, in fixed
order, the current observer and terminal files (4 KiB each), diagnostics
and syscall files (8 MiB each). The pinned CLI must preserve these bytes in
its private stdout pipe. The host checks frame sizes and classifies in memory.
Only sanitized evidence is retained; never log or save the raw frame. Treat
the private pipe as sensitive. The exporter budget is 1 second and the host
call budget is 2 seconds.
A client timeout does not prove guest termination. Remove only the known
capture files under the private root. That removal does not undo changes
to guest memory, file metadata or clocks.

The frozen shadow rule requires a trace with no unresolved effect, an
independently bounded effect scope and no previous unresolved live effect.
The current Freight guest does not provide that scope. Do not count a clean
root exit, absent decoded write or removed files as proof of equivalence.
Retain reason counts and actual measurements even if there are no nominees.

## Measurement callback

Set `FREIGHT_LIVE_PROBE` to the operator's absolute callback path, or omit it.
Use the same setting for both arms. The arguments are phase, step, sandbox
ID, snapshot ID, generation, VMM PID, VMM start ticks, nonce and ACK path.
The callback owns its raw samples. It writes the nonce and newline to the
ACK path only after it confirms the remote probe ended, then exits zero.
Failure or timeout prevents a transition. The callback runs synchronously
at `pre-tool`, `first-reply`, `pre-publish`, and `restore-ready`. It is not a
tool call, and none of its data enters the trace rule. Use operator setup and
post-oracle hooks for samples outside the replay.

Keep Consider, call and restore clocks, guest Linux memory and host
cgroup/PSS/file-cache values separate. Do not wake a suspended VM for a
sample. Do not use matching final artifacts as proof of equal work.

## Optimistic live skip

This experiment adds two explicit modes. It does not change the historical
OFF/ON or fixed-skip comparison. Apply `freight-optimistic-live.patch` after
the two patches in [Build](#build). Copy the host Python files and build the
runner again. Keep the guest collector and exporter pins unchanged.

Use `--freight-disposable-arm stock --freight-live-trace optimistic-shadow`
for the control. Use `--freight-disposable-arm stock --freight-live-trace
optimistic-execute` for the treatment. Create a new private repository,
service and output for each. Use the pinned original trial and schedule.
Only the execute mode can use the current trace to release without a save.

### Frozen rule: `freight-optimistic-concrete-v1`

Require a current nonce and command binding, verified independent drain,
observer exit, cleanup, a valid capture and a matching terminal root exit.
Missing, clipped, malformed, or incomplete captures cannot nominate.
Unmatched unfinished syscalls are incomplete records. Keep ordinary
scope gaps and original effect labels. A scope gap is not evidence of a change.
An earlier live boundary keeps its effects unresolved until a publication.

For an `unavailable-syscall-result` gap, the optimistic receipt adds
`coverage.unavailable_syscall_result`. It includes fixed reason counts
and a saturation flag. Each count stops at 255. The counters do not
link restart records, make a trace complete, or change the verdict.

Veto on these affirmative observations:

- Positive byte count from a write or selected transfer to a decoded file
  descriptor with an absolute filesystem path.
- Successful open with truncate, `creat`, or exclusive creation, with a
  decoded returned file descriptor on a filesystem path.
- Successful file mutation with a decoded pathname or file descriptor.
  A relative pathname needs a decoded directory descriptor.

Exclude `/dev`, `/proc` and `/sys` from these file rules. A write-capable open,
an error return, a private pipe or a private offset is not a veto by itself.
Unresolved pathname syntax, nonexclusive creates, aliases, and file metadata
updates from reads can escape these tests. The trace does not establish
cross-call queue or open-file-description holders. It does not prove
attributed feed progress, external effects, shared mappings, or async work.
It cannot separate all runtime setup from workload file changes. These
limitations can cause false candidates or false vetoes.

### Local rule: `freight-optimistic-mapping-v1`

This separate rule retains the frozen capture and adds one possible-write
veto. A successful `mmap` or `mmap2` with `PROT_WRITE` and `MAP_SHARED` or
`MAP_SHARED_VALIDATE` vetoes. This includes shared anonymous mappings.
Failed, private, and read-only mappings do not trigger this veto. Report
the count as `possible_writes.writable-shared-mapping`, not as a data
change. Use the same explicit pin in both comparison arms. The frozen
runner does not select this rule.

This rule does not track existing mappings, later protection changes, or
stores to memory after a mapping succeeds.

### Local attachment control: `freight-optimistic-tool-v2`

`guest-trace --live-tool` is a local attachment control. It starts the
existing observer on the task that will exec the tool. It does not trace
the invoking command. The tool does not exec without a positive attach
acknowledgment backed by the kernel's tracer PID. The observer follows
descendants. The capture can show a successful root exec, but cannot
prove that it was the gate's first exec. An attach acknowledgment,
timestamp, executable name, or first observed exec does not prove this.
If the initial record is missing, a later exec can look like tool start.

The current collector supplies no independent proof of the gate-to-tool
boundary. The new rule always refuses nomination with
`unverified-tool-start`. It reports observed writes as diagnostics under
`effect_scope: unverified-capture`, not as tool-only effects. No observed
write is discarded because it precedes the first recorded exec.

A qualifying collector must independently identify the exact gate exec
transition for the nonce and tracee lifetime. For example, require the
tracer to observe the gate's `PTRACE_EVENT_EXEC` before tool user code
runs. Bind that event to its exact record in the exported syscall stream.
An absent, unmatched, or ambiguous event must refuse. Do not infer the
boundary from the text stream alone.

Bind the rule pin before dispatch. Keep the collector profile, terminal
evidence, and all existing observation checks. Retain well-formed unknown
and restart counts without treating them as malformed. Refuse malformed
FD annotations and invalid `mmap` or `mmap2` arguments. Keep concrete and
possible-write detection. No result authorizes production reuse.

The local control does not establish a usable `runc exec` path. Do not
mount the private trace root into the workload. Qualification must first
establish an executable gate inside the container and a private evidence
channel to an observer with unchanged permissions. Verify task and tracer
identity across the PID namespace and independent drain outside the
container. Both arms must use the same explicit rule pin; the frozen
runner does not select it. No pause, release, or restore check changes.

Runc, the launcher, the event feed, and independent effects are not in
the tool trace. The absence of a traced write says nothing about their
effects. Existing mappings, changes to protection on an existing mapping,
and memory stores are not tracked. Ptrace can also change exec behavior
for a credential-changing executable; do not infer equivalence from a
local ordinary executable.

### Pause, release, and inspection

Both modes use the same observer, classifier and measurement hooks. The
guard checks tool progress, workload/feed roster, due time and provider
identity independently. It checks again before a native operation. Known
late progress or an expired deadline leaves the guest live. Uncertain
observer lifetime, identities, or catalog lineage stops the run.

Use stock publication if the arm has no verified child. Do not skip the
final boundary. If stock can pause at that boundary, publish and inspect
the restored final generation. Otherwise inspect the actual final live
guest only after the final wait and after terminal progress and binding
checks. Do not advance inspection on an unverified final guest.

The skip uses the existing DELETE, pidfd exit and GET 404 checks. It records
each committed catalog record hash before and after release. It does not
create a pack or advance the arm's latest snapshot. The next request
restores that same child in a fresh VM before dispatch. No retry, fallback
restore or re-execution is allowed after ambiguous release or restore.

### Operator qualification

Retain the verified point-v1 and host-cut adapters from the audited control
kit. Set `POINT_BINDINGS` and `FREIGHT_LIVE_PROBE` identically in both arms.
The helper uses the existing point-v1 adapter with these settings. Host cuts
do not contact an absent guest. Do not copy or change an old run directory,
scope marker or seed repository. Record exact combined kit pins.

After independent tester and reviewer clearance, the operator can run
`live_native_fixture.py SERVICE VM OUTPUT PINS --optimistic` in the private
service. The fixture holds the same exclusive provider lock as the helper
through both transitions and restores. It requires a qualified veto from
a successful decoded write to the fixture sentinel. Its receipt records
only a boolean match, not the path or raw trace. It requires a real
publication, a fresh restore, an observed candidate, a real no-publication
release and a second restore of the same child. It checks the original reply
streams and retained file. An unqualified trace or a missing candidate fails
the fixture. Do not force a skip or tune the rule to obtain one.

The optimistic fixture writes `baseline-census-progress.json` for its
first census exec. The guest emits fixed nonce-bound markers to stderr.
The host records marker receipt times, CLI spawn, each pipe EOF, CLI exit,
and any deadline. The original stdout goes to the existing roster check.
The 15-second CLI budget matches the stock helper. The provider lock stays
in force. An `end` marker does not qualify the census. The fixture requires
a successful CLI exit, both pipes closed, and valid roster output.

Marker times are host receipt times, not guest execution times. A missing
marker can mean delivery failed or the CLI buffered stderr. A host
deadline does not identify a guest stall or prove guest termination.
No raw output or extra guest probes are retained for this receipt.

Review the fixture receipts before running the full shadow control. Do not
run the full treatment if no candidate qualifies. Keep all original waits,
including the final wait. Compare actual stream hashes, exit status, passive
completion and both final checks. Report the first difference. Counts and
costs are diagnostic if work or measurement coverage differs. A skip's zero
new checkpoint bytes does not imply zero device I/O or a safe reuse.
