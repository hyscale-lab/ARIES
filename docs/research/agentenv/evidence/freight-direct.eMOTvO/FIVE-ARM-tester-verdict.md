# Five-arm kit: tester verdict

**PASS — local checks. This is not approval for a guest run.**

The checks used kit version 3 and the X2 control kit. I did not run
`FIVE-ARM-check.py`. I used only scratch copies for pilot and phase checks.
I did not access a worker, use SSH, launch a run, or delegate.

- **Kit integrity: PASS.** The manifest passes. Only `pilot.py`,
  `checkpoint.py`, `trace-wrap`, and `sha256sums` differ from control.
  The pinned digests match the ticket. `runner`, `run-pilot.py`, probes,
  and `pair_cleanup.py` match control byte for byte.
- **Existing behavior: PASS.** The 12 unit tests pass. `check_x2.py` passes
  20 subtests. The X2 untraced control/off policy check passes. My synthetic
  `off` and `direct-execute` cases match control actions and reasons.
- **Resident policy: PASS locally.** Synthetic `off` and `direct-execute`
  cases return `live` / `resident_policy` for a completed reply and
  `live` / `first_reply_running` for a running reply. The direct case calls
  the boundary; neither case runs a pre-publish probe or a pause census.
  Phase guards reject mutating phases before `Pilot()` construction.
  Unknown policy and invalid removal-mode values are refused. `audit()` is
  byte-identical to control. Synthetic audit cases return successfully with
  zero publication events; direct mode records the live VM identity.
- **No-deadline policy: PASS.** My synthetic boundary at the deadline
  checkpoints with `stock_checkpoint` under `no-deadline`. With the variable
  unset, it stays live with `next_request_already_due`.
- **Call-directory removal: PASS locally.** Synthetic checks confirm that
  the current directory requires a successful export, earlier directories
  require normal completion, and a running call is kept. Failed `rm` records
  failure without changing the boundary result and retries at a later
  boundary. A successful removal is not retried.
- **Wrapper: PASS for exercised local cases.** Arguments, environment, cwd,
  and standard streams pass through. Exit status, signal status, TERM/INT
  forwarding, wait behavior, receipt, and empty evidence files pass.
  Bad argv, a relative tool path, and an existing call directory are refused.
  The source checks setuid/setgid starts and closed standard descriptors;
  I did not exercise those two refusals at runtime. The wrapper records no
  syscalls.
- **Arm mapping: PASS.** Scratch pilot runs accept all five arms and reject
  an unknown arm before creating `prepared/`. The `FIVE` table matches the
  ticket. New-arm environment values are cleared or set as required. Existing
  arms retain their control paths.

## Guest preflight assumptions not verified locally

- The guest has `/usr/bin/python3` version 3.7 or later. The wrapper uses
  Python syntax that needs 3.6 or later. Pilot startup measurement uses
  `time.monotonic_ns()`, which needs 3.7 or later.
- Python has its standard library, isolated mode (`-I`), `os.fork`,
  `os.execv`, and the Linux directory flags used by the wrapper.
- `/bin/true` exists. The startup measurement also needs `statistics`,
  `subprocess.run`, and `shutil`.
- Linux procfs is mounted and readable for `/proc/<pid>/stat` and
  `/proc/sys/kernel/random/boot_id`. The stat layout and boot ID format match
  the wrapper's parser.
- The wrapper starts without setuid or setgid identity changes. Standard
  file descriptors 0, 1, and 2 are open. The call-directory parent is
  writable, and the call directory does not already exist.
- The guest allows fork, exec, signal delivery, wait, and the wrapper's file
  creation. The tool has an absolute executable path and supports inherited
  cwd, environment, and standard streams.
- `pilot.py` can use `runc exec --user 0:0`, `chown`, and the expected
  container paths and permissions. The workload container has the assumed
  default user and supports `/usr/bin/python3` and `/bin/true`.
- The frozen runner's phase order, trace behavior, and final VM ID handling
  match the locally reviewed runner contract. The runner was not executed.
- Wrapper startup time in the guest is unknown. The reported host timings do
  not establish guest cost.

Before any guest run, verify these assumptions and measure wrapper startup
in the guest. After the run, perform the planned receipt audits.

## Version 4 recheck

**PASS — local checks only. This is not approval for a guest run.**

I read the ticket, developer handoff section 14, and the version-3-to-version-4 diff. I ran tests with a scratch copy of the kit. I did not run `pilot.py` in either kit directory. I did not use SSH, launch a run, or delegate.

- **Digests and kit integrity: PASS.** All four version-4 digests match. `sha256sum --strict --quiet -c sha256sums` passes. `runner`, `run-pilot.py`, probes, and `pair_cleanup.py` match the control kit byte for byte.
- **Environment isolation: PASS.** The focused arm tests exercise stray `FREIGHT_POLICY` and `FREIGHT_REMOVE_CALL_DIR` values on all five arms. Each arm gets its required values; existing arms get neither variable.
- **Removal errors and retries: PASS.** Focused tests cover `TimeoutExpired`, `OSError` (`FileNotFoundError`), and `ValueError`. Each failure records its class, preserves the boundary action and reason, continues the replay, and retries at a later boundary.
- **Export evidence rules: PASS.** Tests confirm failed exports are never deleted and get one `export_failed` skip event. Earlier calls with no export attempt are removed after normal completion. A current call with failed export gets its skip event at its own boundary.
- **Validator: PASS.** Focused tests confirm resident policy plus removal mode is refused with exit 2 before `Pilot()`.
- **Wrapper: PASS.** Focused tests check TERM/INT handlers before fork, child signal disposition and mask restore before exec, argv, environment, cwd, streams, status, signal forwarding, receipt, and refusal paths on scratch directories.
- **Regression tests: PASS.** The 12 unit tests pass. `check_x2.py` passes its 20 subtests. The five-arm focused suite passes all 26 tests.

## Version 5 recheck

**PASS — local checks only. This is not approval for a guest run.**

- **Digests and changes: PASS.** `checkpoint.py`, `sha256sums`, `pilot.py`, and `trace-wrap` match the supplied digests. The manifest check passes. From version 4, only `checkpoint.py` and its manifest entry changed; `pilot.py` and `trace-wrap` are byte-identical.
- **Export failures: PASS.** I ran `RealBoundaryRemovalTest` with the real `direct_boundary` on a scratch copy. `TimeoutExpired`, `OSError`, `ValueError`, non-zero exit, and output above `FILE_LIMIT` each kept the call directory, made no `rm` call, and recorded one `export_failed` skip.
- **No-attempt behavior: PASS.** The real-boundary completion test confirms that an absent decision file is removed after recorded normal completion. An exported file with `bytes` is also removed.
- **Regression tests: PASS.** All 12 unit tests pass. `check_x2.py` passes all 20 subtests.

I did not run `pilot.py` in a kit directory, use SSH, launch a run, or delegate.
