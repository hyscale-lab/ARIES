# Native fix-git replay

## Whole-session comparison

Use `-session-arm stock` or `-session-arm e1` with `-boundary-ledger FILE`,
`-complete-evidence` and `-source-dependency`. Omit `-checkpoint`. Both arms
use the same fixed source and stock provider. The worker checks the frozen
ledger digest and verifies tool identities against the source. The ledger has
two ungrouped bootstrap requests and nine tool groups. No group has permission
to pause. No group has a qualified immutable file view. Both arms therefore
keep the guest live. Zero publishes and zero skips are expected, not savings.
The result includes all boundary decisions, pending admissions, and the latest
published parent at each dispatch. A live dispatch can observe changes made
since that parent. The `responses` audit retains caller and bridge reply hashes.
After release, run `python3 cmd/native-fix-git/verify-session.py SERVICE OUT EXIT_FILE`
inside the verifier namespace. It checks caller receipts against the final bridge
audit, runs the original fresh verifier, checks its reward and test results, and
writes `verified-session.json`. Count a completed session only with this receipt.
Raw boundary rows are admission evidence, not a successful task count.

## Host snapshot artifact control

Use `-artifact-control session-artifact-v1` with the original source, helper,
service and receipt pins. Omit replay flags. The fixed sequencer has no bridge,
listener or external request input. It must create a new private branch directory
and hold its exclusive directory lock before starting any guest. A second
invocation cannot join that branch. The trusted operator provides the dedicated
stock service. The control grants pause between its four serial calls.

`ReadSnapshotArtifact(branch, exact_generation, caller, object, offset, length)`
returns immutable bytes. The only authorized object is `fixture-value`. It has
no guest pathname semantics. The operation checks the explicit generation
against the latest publication under the admission lock. It rejects a foreign
key, dirty branch, pending operation, unknown pause permission, invalid byte
range or digest mismatch. Rejection cannot dispatch to a guest.

After each stock save and source exit, the sequencer restores a disposable
validation VM from the exact committed snapshot. It checks the catalog, guest
identity, fixed root-owned regular file, mode, size and expected bytes. It
confirms validation VM exit before releasing the new generation and artifact
under one admission lock. `view-<id>.json` records catalog and content digests,
layer descriptors, clone identity and validation cost. The workload never opens
the file on an artifact read. No Linux open, atime update or filesystem
notification is part of this separate host operation.

Preparation publishes S0. The four steps read `old` from S0, modify from S0
and publish S2, read `new` from S2, then modify from S2 and publish S4. The
final validation clone must read `end`. `control.jsonl` records reply bytes,
starting generation, actual boundary, operation time and total step time.
Keep all validation restores and preparation costs separate from workload
restores. This is a mechanism control only. It contributes no benchmark skips.

Use separate fresh attempts for `-artifact-failure before-s2` and
`-artifact-failure after-save-s2`. The first must retain the dirty VM and
refuse the old artifact; a recovery checkpoint and validation clone must
return `new`. The second must exit unsuccessfully after the provider save.
No workload restore or verifier release may follow that ambiguous publication.
Keep the provider child for audit until the operator cleans up.

## Ordinary guest file reads

The stock worker rejects `-positive-control isolated-noatime-single-caller`
before guest creation. No guard that enforces exclusive admission and observer
exclusion for the full fixture lifetime has qualified. A command-line flag
or a scan of open descriptors is not such a guard. Ordinary fix-git reads
continue through the guest. Never translate them into host artifact requests.

## Original replay modes

`cmd/native-fix-git` is a worker-side experiment for one recorded TerminalBench2 occurrence. It uses the source digest, run ID, occurrence ID and pristine snapshot specified in `main.go`. It does not register a new ARIES deployment backend.

Run the command inside the stock service's private network and mount namespaces. Give `-source` the occurrence directory, `-helper` the stock `scripts/zb-trace/stock/checkpoint.py` from ARIES `185ebd8`, `-service` the service directory, `-url` its loopback API address, and `-out` a new directory. Set `-call-timeout` to the managed caller's effective timeout. For example, use `900s` for a 900-second task deadline. Use a distinct output directory for each attempt. The process and helper need access to the private store, service credentials, and VMM process information.

Start with the stock no-checkpoint run. Add `-checkpoint` for a single checkpoint between calls 2 and 3. Use identical settings and the same populated base store for the provider off/on runs. The helper must support the selected provider store format. Verify this before measurement. Initial provisioning and readiness probes finish before the schedule starts.

Supply `-runtime-sha256` and `-parent-sha256` from the trusted original recording receipt. They bind the exact private metadata and run result the source loader parsed. Verify the recorded profile, image digest, catalog revision and evaluator provenance when establishing those pins. Do not recompute trusted pins from an unverified copy.

The external caller schedules all 17 requests at their original offsets. Slow native calls can overlap. With checkpointing enabled, both preceding RPCs must finish before the next request arrives or becomes due. A missed gap leaves dispatch open and records `checkpoint_status: missed`. Such a run cannot count as a checkpoint arm. An eligible transition holds admissions across source exit, publication, restore and validation. Deadlines continue while admissions wait. Restore starts no earlier than the third scheduled request. The stock helper checks the snapshot and VMM. The guest probe checks boot ID, user, workdir, repository and verifier isolation.

Default mode uses the canonical caller's strict checks, then requires all Docker response hashes to match. `-complete-evidence` continues across completed calls with different output bytes or exit codes. It does not mask the guest kernel, change any request, retry, or accept a failed transport, write acknowledgement, lifecycle operation or unconfirmed process. The original strict no-checkpoint attempt failed at sequence 2 on a kernel-version difference. A new evidence run does not change that result.

`result.json` retains a row for each source sequence. Compare expected and actual raw hashes, response byte counts, RPC codes, exit codes, operation status, truncation and file payload hashes. Missing, invalid or ambiguous evidence fails the run. Other valid rows remain available. `docker_exact_match` reports raw source equality separately. For native treatment eligibility, require complete evidence for all three arms. Compare each checkpoint arm against the matched native no-checkpoint baseline, not solely against Docker. Preserve every raw drift; do not treat normalization as equality. Verify task output artifacts and obtain a fresh native evaluator receipt per arm. An unexplained difference across native arms precludes a matched performance claim.

After restore, queued requests enter the transport by recorded start offset. Equal offsets retain source order. Outgoing RPC headers open the next admission; earlier requests may still be running. Recorded arrival times and caller deadlines do not restart. A bounded file read returns its requested window and drains the read helper to confirmed exit. A real cancellation during the drain still quarantines the guest if termination is unconfirmed.

The optional `-source-dependency -complete-evidence` mode applies only to this recording. The source completed write 12 before submitting hash probe 13. Native canonical controls observed both the old and new file. In this mode only 13 waits for the exact successful write acknowledgement. Its arrival and original deadline remain unchanged. Other calls retain their schedule. `DependencyWaitNS` is a monotonic elapsed duration, not a timestamp: it measures time in this wait before checkpoint admission and is zero when the acknowledgement was already available. It is not an estimate of added end-to-end latency; waits can overlap checkpoint work.

Use `dispatch_mode=source-dependency-12-to-13` for every baseline, off and on arm in a dependency comparison. Do not pool these results with `dispatch_mode=canonical`. Require `source_dependency_post_confirmed=true`: the caller and bridge must both match the complete raw source reply for 13, which contains the independently verified POST SHA-256. PRE, missing evidence or any other reply fails release. Keep raw sequence 15 hashes and independently verify the reported Git objects on each released guest before deletion. The mode does not classify differing commit IDs as raw matches.

Timing fields are Unix nanoseconds on the caller host:

- `RequestUnixNS`: the external caller reached the RPC interceptor.
- `DispatchUnixNS`: admission ended, immediately before the gRPC client call.
- `FirstReplyUnixNS`: the client received the first gRPC response payload.
- `CompleteUnixNS`: the client observed the end of that sandbox RPC.

A zero timestamp means unavailable. These events do not identify model tool returns or isolated guest CPU time. Use the private bridge audit for the server operation interval. Stock `lifecycle.jsonl` uses host monotonic time, not Unix time. Sample both clocks on the worker before combining those time series. Host memory, I/O, provider counters and verifier execution require independent measurements.

`first_guest_quarantine_cause` identifies the first observed uncertain guest operation. It records the source sequence, operation, transport phase and host monotonic timestamp. It can include an HTTP status, process exit code or cancellation category. It contains no commands, file paths, guest output, tokens or raw error messages. A later RPC refused by quarantine does not replace the cause. A null value means that no guest transport quarantine was recorded; other acceptance failures can still quarantine the attempt.

The control process never transfers a model credential. It takes the envd token from the stock helper's private stdout pipe. The private bridge audit can contain guest input and output. Keep that audit on the worker. The envd adapter supports a direct root guest with `python3`, non-PTY processes, binary streams, EOF and shell argument preservation. Canceling a borrowed command closes transport but does not prove guest process termination.

Use `final-sandbox-id` only after successful process exit and `eligible_for_native_verifier: true`. This file is released after bridge revocation and complete audit checks. Any failed or interrupted attempt without this release is quarantined. Delete the guest; never evaluate, reuse or snapshot it. A canceled write can still rename a file after transport closure. `cleanup-sandbox-id`, `initial-sandbox-id`, `bindings.json` and lifecycle events are for cleanup only. The source evaluator score is not a native verifier result.
