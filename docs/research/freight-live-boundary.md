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

Build `guest-trace.c` statically for the guest architecture. Use the pinned
strace 6.8 build from the [shadow setup](freight-syscall-shadow.md). Record the
changed launcher digest and the unchanged strace digest. The stock outer
guest must support `/usr/bin/python3` and its `fcntl`, `hashlib`, `json` and
`signal` modules. Verify them before staging. Do not install packages or
change guest security to meet this requirement.

Stage the same files in both arms under a private root-owned outer tmpfs
`/run/aries-freight-live`. Do not expose it to the workload or event feed.
Use `0700` for the directory and `calls` directory, and `0600` for the empty
`activity` file. Stage `guest-trace`, `strace`, `classify.py` and `live_export.py`.
The host `freight-live-pins.json` maps these four names to their exact
SHA-256 digests. Do not put a credential in the file.

## Native fixture gate

Only the operator runs this control in an approved disposable service.
Use a freshly restored copy of the pinned seed. Keep the workload and feed
idle. Run the following inside the service namespace:

```sh
python3 -B scripts/zb-trace/stock/live_native_fixture.py \
  "$SERVICE_DIRECTORY" "$VM" "$OUTPUT" "$PINS"
```

The fixture asks the existing client to run two short real guest commands.
It checks stdout, stderr and the actual CLI exit `17`. It requires a bounded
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
inodes before reading the bounded files. Only sanitized JSON leaves the VM.
The exporter budget is 1 second and 16 KiB; the host call budget is 2 seconds.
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
