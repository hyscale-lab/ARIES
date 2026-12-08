# F1C tester verdict — revision 3

**Result: PASS for the requested digests and local checks.** This result does not approve worker execution. No worker contact, root action, SSH, service start, staging, VM launch, source edit, plan edit, or receipt edit occurred.

## 1. Check flow

```mermaid
flowchart LR
  D[Check requested digests] --> H[Run copied harness with fake sudo]
  H --> B[Run seven local behavior probes]
  B --> P[Check plan syntax, Python, placeholders, and literals]
  P --> V[Record local verdict]
```

The launcher fixes seed copying, read-only binds, and canonical-path checks at [`F1C-scope-serve.sh`](F1C-scope-serve.sh#L102). The plan carries the P1–P9 corrections in [`F1-native-run-plan.md`](F1-native-run-plan.md#L149). The detailed results follow.

## 2. Requested digests

Each actual SHA-256 matches `F1C-operator-handoff.md:13-20`.

| File | Expected and actual SHA-256 | Result |
| --- | --- | --- |
| `F1C-scope-serve.sh` | `761f4306f18f905d57c9537ca727d09f492e92db5f57c865480f9c49280f5018` | PASS |
| `F1-native-run-plan.md` | `d6131d44b8e860328b70a06e73748c205f8a0eb736ae5b1936dab6705fe509da` | PASS |
| `F1C-local-mocks.sh` | `b0dcc6d08c89e77f1fc2961d50bb88d2a2dd7e62eb6c406ed7cd74aaf9ad4a6e` | PASS |

The other five handoff digests also match: `F1C-f1cli.sh`, `F1C-vmm-holder.py`, `F1C-scope-teardown.sh`, `F1C-local-mocks.out`, and `F1C-plan-checks.out` (`F1C-operator-handoff.md:14-19`).

## 3. Fake-sudo safety and harness

The harness creates an executable fake `sudo`, puts its directory first in `PATH`, and makes the fake log arguments and exit 77 (`F1C-local-mocks.sh:7-20`). I checked that tool commands do not bypass this fake through an absolute `sudo` path. `sudo -n true` failed with exit 1 and `sudo: a password is required`.

I copied the tools and harness under `/tmp/opencode`, copied the read-only RUNBOOK reference, and changed only `D` in the copied harness. The run reported **96 pass, 0 fail**. All 96 pass labels matched `F1C-local-mocks.out`. The RUNBOOK chain comparison also passed.

## 4. Seven behavioral probes

1. **Launcher S1–S3 — PASS.** From `/`, the seed-copy mock copied and verified 23 files. The bind mock verified the read-only remount order. Scope-parent symlink, dot-segment backing, and backing symlink cases refused (`F1C-local-mocks.sh:110-137`; `F1C-scope-serve.sh:111-135,176,214`).
2. **P1 return-code path — PASS.** The background branch writes and reads `$OUT/cli/rc.txt`; a local background-process check preserved exit 23 (`F1-native-run-plan.md:655-665`).
3. **P2–P3 status source — PASS.** Step 20 snapshots `TOOLRC`; verifier and denial checks use it after later `crc` captures (`F1-native-run-plan.md:666,763-774,807-819`).
4. **P4 listener filter — PASS.** Synthetic clean listener output selected the expected branch; an unexpected listener selected the stop branch (`F1-native-run-plan.md:255-266`).
5. **P5 setup literals — PASS.** `RUN`, primary and fallback `BACKING`, and `MANIFEST` are set as literals. Fallback is limited to the R2 missing-directory refusal (`F1-native-run-plan.md:149-157,174-187`).
6. **P6 denial diagnostic — PASS.** The D6 command reads at most 4096 bytes and counts `Permission denied`; the denial step requires a count of one or more (`F1-native-run-plan.md:746-760,807-828`).
7. **P7–P9 identity checks — PASS.** Step 28 re-reads boot identity and calls `peer_bind` before deletion. Step 9 checks server start ticks against `server.start`. The plan defines `BOOT` as the boot ID of this launch; the unsupported seed-boot comparison is absent (`F1-native-run-plan.md:315-317,342-347,440-445,882-914`).

## 5. Plan checks and limits

All **33 Bash blocks** passed `bash -n`. All **5 embedded Python snippets** passed Python 3.9 grammar parsing. No Bash placeholder remained. The setup-literal checks passed. `F1C-plan-checks.out` also records `blocks=33 fails=0`.

The watchdog chain comparison passed (`F1C-local-mocks.sh:244-247`). `shellcheck` was not installed, so the harness did not run it (`F1C-local-mocks.out:1-6`). These checks test local mocks and plan text only. They do not prove worker, mount, registry, or VM behavior.

**Sources:** `F1C-operator-handoff.md`, `F1C-local-mocks.sh`, `F1C-local-mocks.out`, `F1C-plan-checks.out`, `F1C-scope-serve.sh`, `F1-native-run-plan.md`.
