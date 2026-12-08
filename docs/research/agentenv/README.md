# AgentENV sandbox memory study: reports and evidence

This directory holds the reports, design records and run receipts of the snapshot and
syscall-tracing experiments on the Harbor Freight Dispatch replay. All files are byte-identical
copies of the study workspace. The check scripts are in `scripts/snapshot-trace/`.

## Layout

| Repository path | Origin |
|---|---|
| `*.md`, `*.json`, `snapshot-reuse-*`, `fix-git-evidence/` | `/home/user/ntu/AgentENV` |
| `evidence/freight-direct.eMOTvO/` | `/tmp/opencode/freight-direct.eMOTvO` |
| `evidence/freight-x2-report.myTX9r/` | `/tmp/opencode/freight-x2-report.myTX9r` |
| `evidence/team.lQMPNH/` | `freight-pair-accounting` and the launcher files of `full-stock-shadow-v1` |
| `evidence/misc/` | Small files of the F1, F1B, F1C and X2 stages under `/tmp/opencode` |
| `evidence/kits/` | The `sha256sums` file of each frozen kit |

The reports cite their sources by the original absolute paths. Read
`/tmp/opencode/<name>/...` as `evidence/<name>/...`.

## Main documents

- `freight-five-arm-report.md`: five arms under one precondition set (final report).
- `freight-no-deadline-report.md`: direct modes without the deadline veto, the untraced control
  and the cold-seed runs.
- `freight-snapshot-experiment-report.md`, `freight-syscall-step-report.md`,
  `freight-checkpoint-comparison.md`: the earlier checkpoint pairs.
- `sandbox-memory-decisions.md`, `must-store-set.md`, `checkpoint-grace.md`: design memos.
- `snapshot-reuse-plan.md`, `snapshot-reuse-tickets/`, `snapshot-reuse-evidence/`,
  `snapshot-reuse-e1-results.md`, `snapshot-reuse-final-report.md`: the snapshot-reuse stage.
- `GLOSSARY.md`: the terms of the experiments.
- `freight-trajectory-commands.json`: the 15 commands of the replayed trial.

## Check scripts

The scripts keep their content. Only the names follow the directory `scripts/snapshot-trace/`.

| Repository | Original name |
|---|---|
| `five_arm_check.py` | `freight-direct.eMOTvO/FIVE-ARM-check.py` |
| `five_arm_subcount.py` | `freight-direct.eMOTvO/FIVE-ARM-subcount.py` |
| `x2_check.py` | `x2-no-deadline.OzisCX/check_x2.py` |
| `x2_untraced_control_off_policy_check.py` | `freight-direct.eMOTvO/X2-untraced-control-off-policy-check.py` |
| `x2_untraced_control_ast_check.py` | `freight-direct.eMOTvO/X2-untraced-control-ast-check.py` |
| `f1a_check_shared_budget.py` | `freight-direct.eMOTvO/F1A-check-shared-budget.py` |
| `syscall_split.py`, `syscall_program.py` | `freight-x2-report.myTX9r/` (same names) |

The kit checks run against scratch copies of the frozen kits; see the usage text of each
script. The frozen kits are not in the repository.

## Not included

- Binaries: the frozen kits, `strace`, `fixture`, `runner`, `live-export` and `guest-point`.
- `freight-direct.eMOTvO/F1-native-phase-a-receipt.md`: it names an internal worker address.
- The message corpus of `/tmp/opencode/team.lQMPNH` and the other team directories.
- The repository worktree under `/tmp/opencode/x2-no-deadline.OzisCX/aries`.
