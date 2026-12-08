# F1C — Fresh service scope launcher and held lifetime handle

**Dependencies:** Run plan `F1-native-run-plan.md` steps 1, 2, 6, 10 and 28.
Phase A receipt `F1-native-phase-a-receipt.md` items O1, O3, O4, O8 and D1.
Worker-host root for the launcher needs the written permission of the user
before execution. Writing and local checks need no worker access.

**Scope:** Exact command text for four operator tools, written and checked
locally, each in its own file under `/tmp/opencode/freight-direct.eMOTvO` with
its SHA-256. No execution on the worker in this ticket. No change to the kit, the
executor, the replay runner, the tracer, the pinned server, registry, CLI or
seed, and no change to the stock scope.

1. `F1C-scope-serve.sh`. Starts the fresh F1 service scope on the worker as
   root, in the stock design (`smoke.sh serve`, `tb41-service.sh:31–42`):
   `unshare --mount --net --propagation private`; fresh home, run, tmp and xdg
   under one new scope directory; a random API key in the scope credential file;
   the registry and the provider server from the pinned binaries
   (`/local/zb-study3-stock/server-bundle/server`, digest `19b402c8…`); a
   snapshot store with only the seed record `01a22655-…` and its 23 files from an
   independent backing whose hashes match the manifest `7d725507…`; no default
   route; no external event feed; a PID file. It must not read, write or signal
   the stock scope `agentenv-stock-reopen.service` or its four VMs. It must share
   no home, netns or store with the stock scope.
2. `F1C-f1cli.sh`. The route for operator `aenv` calls into the scope: the
   watchdog chain of RUNBOOK section 5 around the CLI, with the entry into the
   scope netns and the scope credential. One entry point for every call of the
   run plan. The operator never prints the key.
3. `F1C-vmm-holder.py`. The held lifetime handle of addendum B2. Open
   `os.pidfd_open` on the VMM peer PID. Print `held <pid> <start ticks>
   <monotonic_ns>`. Write `exited <monotonic_ns>` when `poll` reports `POLLIN`.
   Read-only. No signal, no wait. Python 3.9 or later, standard library only.
4. `F1C-scope-teardown.sh`. Close the scope after E2. Verify the server PID,
   start time and executable. Send TERM to that PID only. Require the server and
   the registry to exit. Leave the stock scope unchanged.

## Acceptance

- Each file passes `sh -n` or `bash -n`, and `shellcheck` if it is installed.
  The Python file passes `python3 -B -m py_compile`. Record what ran.
- Refusal tests come before any change. The scope directory must be new. The
  seed hashes must match. The stock scope PIDs and the four VM PIDs are recorded
  before and compared after. A difference stops.
- Every root command names its actor. Every stop condition is in the file or in
  the run plan step that uses the file.
- The operator can use the credential only through `F1C-f1cli.sh`. Record the
  credential as a hash and a mode flag only.
- Local mocks: run the refusal paths with a fake scope directory and a wrong
  seed hash. Run `F1C-vmm-holder.py` on a local child process and show the
  `held` line and the `exited` line in monotonic order.
- Update run plan steps 1, 2, 6, 10 and 28 to use these files. Mark each place
  where the plan changed.

## Handoff

`F1C-operator-handoff.md` with the four files, their SHA-256 values, the checks
that ran, the mock results, and every property that needs native proof.

## Stop

- A design choice that touches the stock scope, shares its store or netns, or
  needs a change to a pinned component.
- The stock design does not give a route for operator `aenv` calls into the
  scope netns, or a credential access that keeps the key out of every output.

No SSH, sudo, worker access, service start, staging, VM launch, checkpoint, skip
or further delegation in this ticket.
