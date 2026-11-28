# Native fix-git replay

`cmd/native-fix-git` is a worker-side experiment for one recorded TerminalBench2 occurrence. It uses the source digest, run ID, occurrence ID and pristine snapshot specified in `main.go`. It does not register a new ARIES deployment backend.

Run the command inside the stock service's private network and mount namespaces. Give `-source` the occurrence directory, `-helper` the stock `scripts/zb-trace/stock/checkpoint.py` from ARIES `185ebd8`, `-service` the service directory, `-url` its loopback API address, and `-out` a new directory. Set `-call-timeout` to the managed caller's effective timeout. For example, use `900s` for a 900-second task deadline. Use a distinct output directory for each attempt. The process and helper need access to the private store, service credentials, and VMM process information.

Start with the stock no-checkpoint run. Add `-checkpoint` for a single checkpoint between calls 2 and 3. Use identical settings and the same populated base store for the provider off/on runs. The helper must support the selected provider store format. Verify this before measurement. Initial provisioning and readiness probes finish before the schedule starts.

The external caller schedules all 17 requests from the original start offsets. None overlap in the bound source. Admission waits for the preceding RPC to finish. Call deadlines include this wait. After the second RPC, the checkpoint arm holds new admissions across source exit, snapshot publication, replacement restore and validation. Restore starts no earlier than the third scheduled request. The helper verifies VMM and snapshot identity. The guest probe checks the boot ID, root user, workdir, repository and verifier isolation. The probe runs inside the measured restore interval.

`result.json` contains source and replay response hashes keyed by source sequence. A successful caller can have hash drift. The managed caller treats some mismatches as fatal and cancels outstanding requests. Missing calls make the run incomplete. Inspect the private audit for failure details. The adapter does not rerun or grade missing calls.

Timing fields are Unix nanoseconds on the caller host:

- `RequestUnixNS`: the external caller reached the RPC interceptor.
- `DispatchUnixNS`: admission ended, immediately before the gRPC client call.
- `FirstReplyUnixNS`: the client received the first gRPC response payload.
- `CompleteUnixNS`: the client observed the end of that sandbox RPC.

A zero timestamp means unavailable. These events do not identify model tool returns or isolated guest CPU time. Use the private bridge audit for the server operation interval. Stock `lifecycle.jsonl` uses host monotonic time, not Unix time. Sample both clocks on the worker before combining those time series. Host memory, I/O, provider counters and verifier execution require independent measurements.

The control process never transfers a model credential. It takes the envd token from the stock helper's private stdout pipe. The private bridge audit can contain guest input and output. Keep that audit on the worker. The envd adapter supports a direct root guest with `python3`, non-PTY processes, binary streams, EOF and shell argument preservation. Canceling a borrowed command closes transport but does not prove guest process termination.

After bridge revocation, use `final-sandbox-id` for independent verifier evaluation and cleanup. The adapter does not delete that sandbox. On failures, reconcile the private store with `initial-sandbox-id`, `bindings.json` and lifecycle events. The source evaluator score is not a native verifier result.
