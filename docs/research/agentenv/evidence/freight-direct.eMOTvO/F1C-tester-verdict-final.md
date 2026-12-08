# F1C final tester verdict

**Result: HOLD.** Every requested digest matches the handoff. One PL2 text mismatch remains in the plan: step 20 still names the wrong return-code path. No worker contact, root action, SSH, staging, VM launch, or source, plan, or receipt edit occurred.

## 1. Check flow

```mermaid
flowchart LR
  D[Verify digests] --> H[Run copied harness with fake sudo]
  H --> B[Run eight local behavior probes]
  B --> P[Check plan syntax and review fixes]
  P --> V[Record HOLD for unresolved PL2 text]
```

The launcher digest passes the review corrections. The plan has valid syntax, but PL2 is incomplete in [step 20](F1-native-run-plan.md#L628). See [digest results](#2-digests), [local tests](#3-harness-and-safety), and [plan checks](#5-plan-checks).

## 2. Digests

Actual digests match `F1C-operator-handoff.md:15-22`.

| File | SHA-256 | Result |
| --- | --- | --- |
| `F1C-scope-serve.sh` | `599c310d637a17bc7b2af5f7de41439880e8c9547bceabe36e0ec590e8c870c3` | PASS |
| `F1-native-run-plan.md` | `c73e476932a3c12cd1a8f8b3917ce2507aa0a89b7a0fb20825d5e94f89cc3c92` | HOLD: PL2 text mismatch |
| `F1C-local-mocks.sh` | `5ae6941c806704c219bf96d4cb75c0934e3ea91ee941168edfa061dcbe62922d` | PASS |
| `F1C-f1cli.sh` | `1372cfe9d752c95051abbf9225eeb4e77e44e82bda44629352093618bdeb43a5` | PASS |
| `F1C-vmm-holder.py` | `cef391e061a9dfd12be7171bf0b09080cecffc1f235a5c2403ec3e0e95b59e15` | PASS |
| `F1C-scope-teardown.sh` | `92ce107646d63e162eacce6172d1e491d6912fc82c89201fcc7e6c1946b0735d` | PASS |
| `F1C-local-mocks.out` | `aa8a341240b15c220e818f5694619af89b8f40e8039f34a0ca83f9b51b08f050` | PASS |
| `F1C-plan-checks.out` | `21ba04a26d3c61de51c1cd988bc8cbd2b04af3a717ed5de269931fa9407867dc` | PASS |

## 3. Harness and safety

I copied the tools and harness to `/tmp/opencode/f1c-final.LNKXFm`. I changed only `D` in the copied harness and copied its RUNBOOK reference. The harness creates fake `sudo`, puts its directory first in `PATH`, and makes it log arguments and exit 77 (`F1C-local-mocks.sh:7-20`). A separate local check confirmed `command -v sudo` resolved to the fake and that it logged `-n true` and returned 77.

Real `sudo -n true` failed with exit 1 and `sudo: a password is required`. The copied harness reported **101 pass, 0 fail**. All 101 labels matched `F1C-local-mocks.out`. No command ran as root.

## 4. Behavioral probes

All seven revision 3 probes passed again:

1. **S1–S3 launcher behavior:** seed copy from `/` copied and verified 23 files; read-only bind order passed; dot, dot-dot, symlink, and scope-parent checks refused unsafe paths (`F1C-local-mocks.sh:110-137`; `F1C-scope-serve.sh:101-135,176,214`).
2. **P1 return-code path:** the background branch writes and reads `$OUT/cli/rc.txt`; the local background check preserved exit 23 (`F1-native-run-plan.md:659-672`).
3. **P2–P3 status source:** `TOOLRC` preserves the fixture exit value for verifier and denial checks (`F1-native-run-plan.md:666,773,807-819`).
4. **P4 listener filter:** synthetic clean and unexpected listener lists selected the expected branches (`F1-native-run-plan.md:255-266`).
5. **P5 literals:** `RUN`, primary and fallback `BACKING`, and `MANIFEST` are literals; fallback requires the R2 missing-directory refusal (`F1-native-run-plan.md:149-157,174-187`).
6. **P6 denial count:** a synthetic diagnostic file returned two matches within the first 4096 bytes and ignored a later match (`F1-native-run-plan.md:754,809-828`).
7. **P7–P9 identity checks:** step 28 re-reads boot and peer identity; step 9 checks server start ticks; `BOOT` names this launch, not a seed value (`F1-native-run-plan.md:315-317,342-347,440-445,882-914`).

The new L1 probe also passed. A forced redirection failure inside `record_pid` returned 1 and printed the `STOP: a command failed at line …; the scope closes` line. The launcher enables `-E` and installs this trap (`F1C-scope-serve.sh:51,77,325`).

## 5. Plan checks

All **33 Bash blocks** passed `bash -n`. All **5 Python snippets** passed `ast.parse(feature_version=(3, 9))`. No placeholder remained in a Bash block. The independent checks match `F1C-plan-checks.out:1-38`.

**PL1 — PASS.** Setup creates only `$SPOOL/raw` and checks that `$SPOOL` has mode 0700 (`F1-native-run-plan.md:112`).

**PL2 — HOLD.** Step 14 now checks `crc`, as required (`F1-native-run-plan.md:513`). But step 20 still says the background branch writes and reads `$OUT/rc.txt` (`F1-native-run-plan.md:628-631`). The code writes and reads `$OUT/cli/rc.txt` (`F1-native-run-plan.md:667,672`). The handoff says both PL2 text fixes are complete (`F1C-operator-handoff.md:235-236`), but the step 20 prose does not match the code.

`shellcheck` was not installed, so it did not run (`F1C-local-mocks.out:1-6`). Local mocks do not prove worker mount, registry, or VM behavior.

**Sources:** `F1C-review-findings-r2.md`, `F1C-operator-handoff.md`, `F1C-local-mocks.sh`, `F1C-local-mocks.out`, `F1C-plan-checks.out`, `F1C-scope-serve.sh`, `F1-native-run-plan.md`.
