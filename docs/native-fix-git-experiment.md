# Native fix-git replay

`cmd/native-fix-git` is a worker-side experiment for one recorded TerminalBench2 occurrence. It uses the source digest, run ID, occurrence ID and pristine snapshot specified in `main.go`. It does not register a new ARIES deployment backend.

Run the command inside the stock service's private network and mount namespaces. Give `-source` the occurrence directory, `-helper` the stock `scripts/zb-trace/stock/checkpoint.py` from ARIES `185ebd8`, `-service` the service directory, `-url` its loopback API address, and `-out` a new directory. Set `-call-timeout` to the managed caller's effective timeout. For example, use `900s` for a 900-second task deadline. Use a distinct output directory for each attempt. The process and helper need access to the private store, service credentials, and VMM process information.

Start with the stock no-checkpoint run. Add `-checkpoint` for a single checkpoint between calls 2 and 3. Use identical settings and the same populated base store for the provider off/on runs. The helper must support the selected provider store format. Verify this before measurement. Initial provisioning and readiness probes finish before the schedule starts.

Supply `-runtime-sha256` and `-parent-sha256` from the trusted original recording receipt. They bind the exact private metadata and run result the source loader parsed. Verify the recorded profile, image digest, catalog revision and evaluator provenance when establishing those pins. Do not recompute trusted pins from an unverified copy.

The external caller schedules all 17 requests at their original offsets. Slow native calls can overlap. With checkpointing enabled, both preceding RPCs must finish before the next request arrives or becomes due. A missed gap leaves dispatch open and records `checkpoint_status: missed`. Such a run cannot count as a checkpoint arm. An eligible transition holds admissions across source exit, publication, restore and validation. Deadlines continue while admissions wait. Restore starts no earlier than the third scheduled request. The stock helper checks the snapshot and VMM. The guest probe checks boot ID, user, workdir, repository and verifier isolation.

Default mode uses the canonical caller's strict checks, then requires all Docker response hashes to match. `-complete-evidence` continues across completed calls with different output bytes or exit codes. It does not mask the guest kernel, change any request, retry, or accept a failed transport, write acknowledgement, lifecycle operation or unconfirmed process. The original strict no-checkpoint attempt failed at sequence 2 on a kernel-version difference. A new evidence run does not change that result.

`result.json` retains a row for each source sequence. Compare expected and actual raw hashes, response byte counts, RPC codes, exit codes, operation status, truncation and file payload hashes. Missing, invalid or ambiguous evidence fails the run. Other valid rows remain available. `docker_exact_match` reports raw source equality separately. For native treatment eligibility, require complete evidence for all three arms. Compare each checkpoint arm against the matched native no-checkpoint baseline, not solely against Docker. Preserve every raw drift; do not treat normalization as equality. Verify task output artifacts and obtain a fresh native evaluator receipt per arm. An unexplained difference across native arms precludes a matched performance claim.

After restore, queued requests enter the transport by recorded start offset. Equal offsets retain source order. Outgoing RPC headers open the next admission; earlier requests may still be running. Recorded arrival times and caller deadlines do not restart. A bounded file read returns its requested window and drains the read helper to confirmed exit. A real cancellation during the drain still quarantines the guest if termination is unconfirmed.

Timing fields are Unix nanoseconds on the caller host:

- `RequestUnixNS`: the external caller reached the RPC interceptor.
- `DispatchUnixNS`: admission ended, immediately before the gRPC client call.
- `FirstReplyUnixNS`: the client received the first gRPC response payload.
- `CompleteUnixNS`: the client observed the end of that sandbox RPC.

A zero timestamp means unavailable. These events do not identify model tool returns or isolated guest CPU time. Use the private bridge audit for the server operation interval. Stock `lifecycle.jsonl` uses host monotonic time, not Unix time. Sample both clocks on the worker before combining those time series. Host memory, I/O, provider counters and verifier execution require independent measurements.

`first_guest_quarantine_cause` identifies the first observed uncertain guest operation. It records the source sequence, operation, transport phase and host monotonic timestamp. It can include an HTTP status, process exit code or cancellation category. It contains no commands, file paths, guest output, tokens or raw error messages. A later RPC refused by quarantine does not replace the cause. A null value means that no guest transport quarantine was recorded; other acceptance failures can still quarantine the attempt.

The control process never transfers a model credential. It takes the envd token from the stock helper's private stdout pipe. The private bridge audit can contain guest input and output. Keep that audit on the worker. The envd adapter supports a direct root guest with `python3`, non-PTY processes, binary streams, EOF and shell argument preservation. Canceling a borrowed command closes transport but does not prove guest process termination.

Use `final-sandbox-id` only after successful process exit and `eligible_for_native_verifier: true`. This file is released after bridge revocation and complete audit checks. Any failed or interrupted attempt without this release is quarantined. Delete the guest; never evaluate, reuse or snapshot it. A canceled write can still rename a file after transport closure. `cleanup-sandbox-id`, `initial-sandbox-id`, `bindings.json` and lifecycle events are for cleanup only. The source evaluator score is not a native verifier result.
