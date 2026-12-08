# F1 native run receipt

**Run status: complete. Steps 0 to 28 ran. No stop condition outside the fix
classes. No cancellation or timeout.**

Date: 2026-12-01, sixth run (`RUN=ed181d51…`). Authority:
`F1-lead-approval-native-run.md` amendment 4 and the lead instruction. Plan at
run time: `9ab21d709838cbedb253bd90811d42b4a6dbf5ecb466c502bedca30c050440e1`
(amendment 4 plus the class c and d edits below). Launcher `d645d682…`,
wrapper `e9e013d7…`, holder `cef391e0…`, teardown `92ce1076…`, kit
`341992cf…`, `join.py` `d675d485…`: all matched on the worker.

## 1. State found before the run, and root actions

- The `d97834ae…` scope was alive (server 787977, ublk 788013). Its VM
  `01a22e34-…` was in the roster as **paused**; the holder showed `exited`.
  Owner checks passed. `aenv delete` ok, roster empty, GET 404, teardown
  `--check` CHECK-PASS, close: `closed: … stock set unchanged (8 tasks)`.
- Removed `home/snapshot-store` (1.8G) and `home/deps` (170M) of `f1-d97834ae…`
  by exact path; logs and records kept (19 entries). Earlier scopes were freed
  before. The `f1-ed181d51…` scope keeps its copies.

## 2. Fix classes applied (each recorded)

| Class | Place | Record |
| --- | --- | --- |
| c | step 8 | auto-resume: not exposed by the detail; the VM lifetime is set by the start option. |
| c | step 9 | `fc_cwd` is logged in the server namespace (`/mnt/...`). `peer_bind` maps `/mnt` to `$SCOPE` for the host read and compares `--api-sock` with the logged form. |
| c | step 21 | `runc ps --format json` gives a PID array. The block reads `.[]`. |
| d | step 17 | Quote order in the `sh -c` text (`test -w '"$ROOT"'" &&`); the guest reported `Unterminated quoted string`. Fixed to `'"$ROOT"' &&`. Read-only check, then passed. |
| d | step 28 | The `^closed: ` grep misses the timestamped teardown line; pattern ` closed: `. Outcome not affected. |
| session | env file | Carry-over of `VM`, `PEER`, `PEER_TICKS`, `BOOT`, `GEN`, `WUID`, `WGID` across ssh sessions; `NONCE` and `TOOLRC` read from `binding.txt` and `cli/rc.txt`. |

Invalid before the fixture calls: my runner did not set `ARGV` per the table,
so two dispatches ran a second read-only `runc ps` (output `[614]`). No
fixture call ran and no guest call directory existed. The two spool
directories were removed and the runner corrected. No fixture call was
repeated.

## 3. Steps

| Step | Result |
| --- | --- |
| 0 | pass |
| 1 | CHECK-PASS; 23 seed files; registry with the read-only data bind; server `pid=796918 start=20489303`; `ublk pid=796953`; serving. Stock set 8 tasks before and after. |
| 2 to 6 | pass: digests, credential 600/0, `data-mount=ro`, roster empty, seed-only catalog, both manifests match, no default route, listeners `18762`, `18763`, `9103`. |
| 7 | `VM=01a23065-0a13-7db2-9bb7-bc445f8dd517`. |
| 8 | `running`, template equals seed, token flag true, singleton roster. |
| 9, 10 | `PEER=797001 PEER_TICKS=20489358`; holder `held 797001 20489358`. |
| 11 | `BOOT=0bdd582c-a10b-4fbe-8e42-c086472010d0`; kernel `6.18.0-agentenv-nestedvirt`; runc `50dcc0b2…`; envd `/agentenv/envd` SHA-256 `1fbf4189…` (comparison unavailable); policy `a80425fb`, `NoNewPrivs 1`, `Seccomp 0`, uid 0, gid 0, no user-ns remap. `WUID:WGID=0:0`. |
| 12 to 14 | kit 7 of 7; four files uploaded; C1b (approved text) `crc=0`, listing equals the addendum table. |
| 16 to 19 | C2 pass; C3 pass after the class d fix (Python 3.13.5, fd 0 open, no TTY, `/workspace`, writable); C4 pass (7 entries, owner 0:0, modes as required); C5 exit 23, 4 and 20 bytes, digests match. |

## 4. Seven calls

| Seq | Arm | Exit | stdout | stderr | Other |
| --- | --- | --- | --- | --- | --- |
| 1 | stock zero | 0 | 0 bytes | 0 bytes | |
| 2 | wrapped zero | 0 | 0 | 0 | receipt `fork 114 15226 121 15231`, `exec 263551 0 163`, `terminal 0 1032 1078`; verifier OK |
| 3 | stock again | 23 | 0 | 0 | |
| 4 | wrapped again | 23 | 0 | 0 | receipt `fork 144 20717 151 20720`, `exec 263551 0 163`, `terminal 5888 1050 1097`; verifier OK |
| 5 | stock late | 23 | 4 bytes `a2e9768f…` | 20 bytes `8a089f10…` | marker `78` after the reply |
| 6 | wrapped late | 23 | 4 bytes `a2e9768f…` | 20 bytes `8a089f10…` | marker `78`; receipt `fork 182 28176 189 28178`, `exec 263551 0 84`, `terminal 5888 49148 49195`; verifier OK; join OK |
| 7 | wrapped denial | 1 | 0 | 0 | `exec 0 0 0`, `terminal 256 191 237`, `drain 1 0 0 237 113 0 0` |

Every watchdog file: 0 bytes. D6 before each verifier call: call directory
`0700`, three files `0600`, owner `0:0`, sizes equal to the receipt counts.
Byte order: stock 5 and wrapped 6 gave the same reply bytes and exit.

## 5. Verifier and join receipts (counts and hashes)

| Seq | tracer | root | syscalls | receipt |
| --- | --- | --- | --- | --- |
| 2 | 114, 15226 | 121, 15231 | 1078 bytes `e8ced206…` | 198 bytes |
| 4 | 144, 20717 | 151, 20720 | 1097 bytes `ba320031…` | 201 bytes |
| 6 | 182, 28176 | 189, 28178 | 51684 bytes `ccc55f18…` | 203 bytes `ac661022…` |

Join, sequence 6: writer 191, fork call `clone`, fork row 177, root terminal
row 510, write row 529, writer terminal row 534, marker `0x78`, digest
`ccc55f18…` equal to the verifier digest.

## 6. Denial counts (negative control)

Syscalls 237 bytes, diagnostics 113 bytes (`len(argv[0]) + 26` = 113),
`Permission denied` count 1, no `started` in `deny`. Verifier with status 1:
`Invalid receipt or incomplete capture`. With `none`: `No independent normal
exit`. Final roster `[614]`: tracer absent.

## 7. Live identity samples

- Sequence 5 (stock): roster during the call `[614,1276,1284]`. Tool: `bash`,
  outer PID 1276, `NSpid 1276 169`, `PPid 1267`, exe `/usr/bin/bash`. The
  sampler's own `runc ps` (1284) excluded by argv.
- Sequence 6 (wrapped): roster `[614,1354,1363,1364]`. Tracer: `strace`, outer
  PID 1354, `NSpid 1354 182`, start ticks 28176, exe SHA-256 `d8debd7e…`.
  Tool: `bash`, outer PID 1363, `NSpid 1363 189`, start ticks 28178,
  `PPid 1354`: direct child of the tracer. Both equal the receipt `fork` line
  and the verifier `tracer`/`root` values.
- Pre-call rosters: `[614]` for every call. Owner binding after the calls: boot
  equal, peer equal.

## 8. Completion and teardown

E1: re-hash clean (`residue-clean 11`: 7 entries and 4 call directories),
no `__pycache__`, marker `x` only. Approved removal with path guard: `crc=0`;
`/workload/rootfs/opt` empty. E2: boot unchanged, peer unchanged, singleton
roster, `aenv delete` ok, roster empty, GET 404, holder `exited
205301147421273` after `held 205126…`. Teardown `--check` CHECK-PASS; close:
`closed: server, registry, ublk daemon and serve script exited; stock set
unchanged (8 tasks)`. Serve log `exit=0`. No F1 process remains.

## 9. Stock process comparison

Process table only, before and after the start, during the run and after the
teardown: the same 8 tasks, same start ticks: 355422 bash 718745; 355434
docker-registry 718760; 355435 server 718760; 355475 uvm-ublk-daemon 718765;
392879 firecracker 5619431; 581641 firecracker 8234399; 583774 firecracker
8388916; 584020 firecracker 8409722. No file of the stock scope was read,
none changed, none signalled.

## 10. Pass or block matrix

| Gate | Result |
| --- | --- |
| A5 | pass |
| B1, B2, B3 | pass |
| C1, C1b, C2, C3, C4, C5 | pass |
| D1 to D6 (seven calls) | pass |
| E1, E2 | pass |
| Records for E4 | "envd and runc reaction to a client disconnect: unverified"; O2 closed with comparison value unavailable; O4 closed; stock scope unchanged. |

Observation: a VM of the previous run was `paused` by the provider after
about one hour idle. The plan's steps ran within about 8 minutes; no pause
occurred during the run.
