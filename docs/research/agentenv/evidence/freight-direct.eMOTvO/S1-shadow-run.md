# S1 — Native shadow run: count legal skips with the direct tool trace

**Pace:** prototype. Report numbers, not ceremony.

**Base:** I2-lite at `0aebdb7` and `adad122`, branch
`experiment/freight-i2-lite-direct`, worktree
`/home/user/ntu/aries/.worktrees/freight-i2-lite-direct`. Runner
`.cache/aries-freight-direct-linux-amd64`, SHA-256
`a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc`.
Assemble as `I2-lite-developer-handoff.md` item 2 says.

**Precondition:** native F1 passes: `ptrace` is admitted inside the workload
container and the verifier receipts qualify.

## Steps

1. Fresh scope with `F1C-scope-serve.sh`, seed only, as in F1.
2. Stage. Kit `strace` and `verify.py` under `/opt/aries-freight-direct` in the
   workload rootfs, owner equal to the workload UID, as the C1b pattern of F1.
   Stage the I2-lite runner and the patched stock tree on the worker, in the
   way the earlier kits were staged (`optimistic-real-freight-pair-v2`:
   `contract.txt`, `freeze.sha256`, `prepare.py`).
3. Run. One VM from the seed. `run-pilot.py … --freight-disposable-arm stock
   --freight-live-trace direct-shadow`. All 15 calls and 61 waits, the original
   recording schedule, both oracles, stock publications only.
4. Collect. Per boundary: the `freight_trace_decision` event with verdict, veto
   reason and candidate flag. Verifier receipts. Tool gaps. The existing guest
   and host memory and I/O probes of the earlier shadow kits; no new probes.
5. Teardown with `F1C-scope-teardown.sh` after the owner checks.

## Rules

- A cancellation or a timeout: report at once, abort the arm.
- `ptrace` denied, or the verifier fails on every call: stop and report.
- Nothing outside the run: no tuning, no second attempt for a better count.

## Output

`S1-shadow-receipt.md`, short: candidates out of 15, veto histogram, verifier
pass count, run duration, tool gaps total, memory points, stock scope unchanged,
teardown proof.
