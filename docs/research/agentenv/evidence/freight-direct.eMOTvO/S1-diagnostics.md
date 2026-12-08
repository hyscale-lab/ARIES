# S1 diagnostics (read-only, spool on the worker)

Spool `f1-native-9d47d097…/kit/prepared/out`. Access: the wrapper, `python3 -B -`
from stdin, no write. Analysis with the kit `verify.py` and `classify.py`.

## 1. The row that made `verify.py` refuse sequence 11

- `freight-direct-11-*.syscalls` is **not in the spool**. `direct_boundary`
  exports the syscalls file only after a passing verifier. The spool holds
  `freight-direct-11-4d2c2893….json` only: `status trace_unknown`,
  `verifier_exit 1`, `verifier_error "Malformed syscall delimiter"`, `exit_code 0`.
  The raw trace was in the VM, which is deleted. The first failing row cannot be
  printed.
- Reason class: `verify.delimiter_end` raises `Malformed syscall delimiter`
  for a token problem inside one syscall row (a quote, bracket or angle
  annotation that does not close as the tokenizer expects).
- Same row walk (ROW, unfinished/resumed join, `complete_call`) over the nine
  exported traces: **0 rows that fail** in each (rows 953, 7082, 662, 457,
  950, 714, 1967, 475, 566 for sequences 1, 10, 2, 3, 4, 5, 6, 7, 9).

## 2. The 10 decisions

Standard gaps on every `trace_received` row (10): `async-and-shared-memory-effects-unverified`, `event-feed-outside-lineage`, `existing-or-changed-mappings-unverified`, `independent-writers-and-observers-unverified`, `inherited-descriptors-not-enumerated`, `interior-event-completeness-unverified`, `no-kernel-loss-counter`, `runtime-and-launcher-outside-lineage`, `runtime-and-workload-effects-not-separated`, `unsupported-or-unresolved-syscall`. The column "other gaps" lists the rest.

| step | seq | status | cand | candidate_reason | concrete effect keys | exit reply / verifier | syscalls bytes | other gaps |
|---|---|---|---|---|---|---|---|---|
| 4 | 1 | trace_received | True | no_concrete_effect_observed | - | 0 / 0 equal | 99899 | effect-scope |
| 5 | 2 | trace_received | False | carried_live_effects | - | 0 / 0 equal | 68469 | effect-scope, carried-live-effects |
| 6 | 3 | trace_received | False | carried_live_effects | - | 0 / 0 equal | 46859 | effect-scope, carried-live-effects |
| 7 | 4 | trace_received | False | carried_live_effects | - | 0 / 0 equal | 95139 | effect-scope, carried-live-effects |
| 8 | 5 | trace_received | False | carried_live_effects | - | 0 / 0 equal | 72120 | effect-scope, carried-live-effects |
| 9 | 6 | trace_received | False | unqualified_observation | - | 0 / 0 equal | 191638 | unsupported-record, effect-scope |
| 11 | 7 | trace_received | True | no_concrete_effect_observed | - | 1 / 1 equal | 49409 | effect-scope |
| 13 | 9 | trace_received | False | concrete_effect | file-data-change, file-metadata-or-name-change, file-truncate-or-create | 0 / 0 equal | 57401 | effect-scope, carried-live-effects |
| 14 | 10 | trace_received | False | unqualified_observation | file-create, file-data-change, file-metadata-or-name-change, file-truncate-or-create | 0 / 0 equal | 906135 | unsupported-record, effect-scope |
| 16 | 11 | trace_unknown | False | unqualified_observation | - | 0 / None refused: Malformed syscall delimiter | None | unverified-start, effect-scope |

Exit comparison: reply exit code equals the verifier receipt exit in all 9
received rows. Sequence 11: verifier refused, no receipt.

## 3. The two rows with `unsupported-trace-record` (sequences 6 and 10)

Record kinds per trace, with the `classify.py` conditions in tool-only mode:

| Kind | seq 6 (1967 rows) | seq 10 (7082 rows) | Flags the gap |
|---|---|---|---|
| plain syscall row | 974 | 6870 | no |
| unfinished row (`<unfinished ...>`) | 486 | 93 | no (joined by resume) |
| resumed row (`<... call resumed>`) | 486 | 93 | no |
| exit row (`+++ exited with N +++`) | 10 | 8 | no (terminal) |
| signal row, strict form (`--- SIGCHLD {…} ---`) | 6 | 7 | no |
| `exit_group(0) = ?` (no numeric result) | 4 | 7 | no (rule checks the suffix only when a number is present) |
| `mmap` with an unknown flag `0x8 /* MAP_??? */` | 1 | 4 | **yes**: `mapping_arguments(fields)` is false |
| row with an fd annotation (`<…->…>`) | 0 | 0 | no |
| line outside `LINE` | 0 | 0 | yes (none here) |

Samples (redacted filter applied; none held a secret):

- `exit_group = ?`, seq 6 row 1447: `226   1796109364.252550 exit_group(0)   = ?`
- `exit_group = ?`, seq 6 row 1570: `227   1796109364.270179 exit_group(0)   = ?`
- `exit_group = ?`, seq 10 row 357: `338   1796109726.843524 exit_group(0)   = ?`
- `exit_group = ?`, seq 10 row 1198: `339   1796109727.268177 exit_group(0)   = ?`
- mmap unknown flag, seq 6 row 1709: `228   1796109364.316686 mmap(NULL, 4096, PROT_READ|PROT_WRITE, 0x8 /* MAP_??? */|MAP_ANONYMOUS, -1, 0) = 0x7fa8f5e8c000`
- mmap unknown flag, seq 10 row 541: `339   1796109726.894419 mmap(NULL, 4096, PROT_READ|PROT_WRITE, 0x8 /* MAP_??? */|MAP_ANONYMOUS, -1, 0) = 0x7f4e3cb47000`
- mmap unknown flag, seq 10 row 1450: `341   1796109727.298797 mmap(NULL, 4096, PROT_READ|PROT_WRITE, 0x8 /* MAP_??? */|MAP_ANONYMOUS, -1, 0) = 0x7f097c8e9000`
- signal row, seq 6 row 251: `219   1796109364.133052 --- SIGCHLD {si_signo=SIGCHLD, si_code=CLD_EXITED, si_pid=220, si_uid=0, si_status=0, si_utime=0, si_stime=1 /* 0.01 s */} ---`
- signal row, seq 10 row 243: `336   1796109726.830847 --- SIGCHLD {si_signo=SIGCHLD, si_code=CLD_EXITED, si_pid=337, si_uid=0, si_status=0, si_utime=0, si_stime=0} ---`
- exit row, seq 6 row 245: `220   1796109364.132116 +++ exited with 0 +++`
- exit row, seq 10 row 359: `338   1796109726.843722 +++ exited with 0 +++`
- unfinished, seq 6 row 110: `220   1796109364.098494 set_robust_list(0x7fc125794e60, 24 <unfinished ...>`
- resumed, seq 6 row 112: `220   1796109364.098642 <... set_robust_list resumed>) = 0`

Result: the gap comes from `mmap` rows whose flag `0x8` the tracer prints as
`MAP_???`. The kernel accepted the flag (the calls returned an address).
