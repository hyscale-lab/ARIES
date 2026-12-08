# Five-arm set: guest preflight result (step 1)

**Status: PASS.** Every guest assumption of the tester verdict holds on the worker. The wrapper `trace-wrap` ran once in the workload container and wrote its three files with exit status 0. The startup cost of the wrapper in the guest is 35.9 ms per call (median wrapped 37.102 ms minus median bare 1.188 ms). The throwaway scope is closed. The stock set did not change. Arm 1 may start.

Scope: run `8e36b2a4cbfc0e2c2188872e89b9ccd5be97c72fa45999ce2366ff4358845195`, spool `$HOME/f1-native-8e36b2a4…`, unit `x2-freight-8e36b2a4….service`. No replay ran.

## 1. Setup

- Kit version 5 transferred to the spool; worker copy passed `sha256sum --strict -c`; `pilot.py` `4559fa61…`, `checkpoint.py` `1c23f6fb…`, `trace-wrap` `15ee17c6…`, `sha256sums` `d8cba41f…`, runner `a1415717…`, `run-pilot.py` `8baf871a…`. No `prepared/`, no `__pycache__`.
- Read-only preflight 23:13:41Z: cgroup v2, `sudo -n` available, the same eight stock tasks, four `firecracker` processes all in the stock unit, no live unit, scope path free.
- Launcher `--check` printed `CHECK-PASS` at 23:14:02Z with the primary backing. `systemd-run` 23:14:17Z with the same properties as the cold-seed runs. `serving` 23:15:23Z: server PID `886908`, start ticks `26354263`; registry data bind `ro,relatime`; no default route; 23 seed files copied and verified; catalog seed-only; `stock-after: 8 tasks, 4 firecracker`.
- Membership: serve `886360/26349919`, server `886908/26354263`, registry `886884/26354158`, ublk `886941/26354268` in the unit cgroup; observer outside; `MainPID` = `serve.pid`; zero stock PIDs in the unit cgroup.
- One VM from the seed with the pilot's call (`aenv start -d --timeout 1800 01a22655-…`) through the approved wrapper `F1C-f1cli.sh`: VM `01a233e5-05be-7061-9996-7f940bd2cd8b` at 23:16:16Z. Roster: one VM, template = seed, `running`. Detail: `running`, token present, `auto {}`.

Every CLI call of this preflight went through `F1C-f1cli.sh`. All calls: zero watchdog bytes, zero stderr bytes. A first attempt of the helper was refused by the wrapper's own `OUT is not empty` precheck (the helper had written its `rc` file into OUT before the call); no CLI call ran in that attempt and nothing changed in the scope. The helper was corrected; the directories of the refused attempt held only that `rc` file and were removed.

## 2. Guest assumptions (workload container, read-only)

| Assumption | Check | Result |
|---|---|---|
| Python 3 version 3.7 or later | `/usr/bin/python3 -c 'sys.version_info'` | **3.13.5**, `ge_3_7 True` (GCC 14.2.0, built Jul 15 2026) |
| `/usr/bin/python3 -ISB` works | `-ISB -c 'sys.flags'` | `isolated=1 no_site=1 no_user_site=1 dont_write_bytecode=1 ignore_env=1`, exit 0 |
| `os.fork`, `statistics` import | `-ISB -c` | `fork True`, `statistics.median([3,1,2]) 2` |
| Also used by the wrapper and the startup script | `-ISB -c` | `os.execv`, `os.O_DIRECTORY`, `os.O_CLOEXEC`, `subprocess.run`, `shutil.rmtree`, `time.monotonic_ns`, `signal.pthread_sigmask`: all present |
| `/bin/true` exists | `test -x`, `runc exec zb-workload /bin/true` | `-rwxr-xr-x root /bin/true` → `/usr/bin/true`; exit status 0 |
| Default exec user is root | `runc exec zb-workload id` (no `--user`) | `uid=0(root) gid=0(root) groups=0(root)`; cwd `/workspace` |
| procfs readable; stat layout; boot id format | `-ISB -c` | `/proc/self/stat` 50 fields after `comm`, start ticks in field 20; `/proc/sys/kernel/random/boot_id` 37 bytes, UUID form |
| Standard descriptors 0, 1, 2 open | `ls -l /proc/self/fd/{0,1,2}` | pipe, pipe, pipe |
| `runc exec --user 0:0`, `chown`, container paths | arm 3 staging (section 3) | all accepted |

Guest boot id `0bdd582c-a10b-4fbe-8e42-c086472010d0` in the container and in the outer namespace (the seed's boot id, as in every earlier run).

## 3. Wrapper staged and run once

Staging as `pilot.py` does for arm 3 (`pilot.py:94–100`): `mkdir -m 700 /workload/rootfs/opt/aries-freight-direct`; `aenv upload` of the kit `trace-wrap` as `strace` (mode 500) and of the kit `verify.py` (mode 400); guest `sha256sum` equal to the kit manifest for both (`15ee17c6…` and `c7c7eb06…`); then `runc exec --user 0:0 zb-workload sh -ec '… chown 0:0 … && chmod 700 … && ls -lan … && test -w …'` gave `drwx------ 0 0 .`, `-r-x------ 0 0 5205 strace`, `-r-------- 0 0 9004 verify.py`.

One run in the runner's form: `runc exec --cwd /workspace zb-workload /opt/aries-freight-direct/strace --freight-evidence /opt/aries-freight-direct/call-0-<nonce> <nonce> 0 0 -- /bin/true`, nonce `52b74c969fa87e3fdb4e9340b941454de324feb62da49fbd7cca57be23fb67b6`.

- Exit status **0**; stdout 0 bytes; stderr 0 bytes.
- Call directory `drwx------ 0 0`; three regular files, all `-rw------- 0 0`: `diagnostics` 0 bytes, `receipt` 179 bytes, `syscalls` 0 bytes.
- Receipt: `F1A1 <nonce> 0 0 0bdd582c-a10b-4fbe-8e42-c086472010d0` / `fork 81 5427 86 5441` / `exec 0 0 0` / `terminal -1 0 0` / `drain 0 0 0 0 0 0 0`. The boot id equals the guest boot id; wrapper and tool PIDs and start ticks are real values. This covers the untested runtime assumptions: fork, `execv`, `waitpid`, file creation with the directory flags, signal mask calls, and no setuid or setgid change (the wrapper refuses otherwise).

## 4. Wrapper startup measurement in the guest

The pilot's `STARTUP` script (extracted read-only from the kit `pilot.py` by `ast`, 855 bytes, `8dd0fe15…`), run as `runc exec zb-workload /usr/bin/python3 -I -B -c STARTUP`, the default user of the container. 20 wrapped runs of `/bin/true` and 20 bare runs; all 40 exit codes 0.

| Series | Median ms | Min ms | Max ms |
|---|---:|---:|---:|
| Wrapped (`trace-wrap --freight-evidence … -- /bin/true`) | **37.102** | 36.632 | 63.381 |
| Bare (`/bin/true`) | **1.188** | 0.990 | 1.811 |

Startup cost of the wrapper: **35.914 ms per call** (median minus median), about 0.54 s for 15 calls. The first wrapped runs were slower (63.4, 53.0, 42.7 ms); from the fifth run on the values stay between 36.6 and 37.8 ms. The bare runs range 0.99 to 1.81 ms. The development host measured 15.28 ms wrapped and 0.41 ms bare; the guest is about 2.4 times slower for the wrapper. After the script, only the manual call directory remained under `/opt/aries-freight-direct`; the 20 `startup-<n>` directories were removed by the script.

Raw values in ns are in `accounting/preflight-wrapper-startup.json`.

## 5. Closure

- `aenv delete 01a233e5-…` rc 0 (`Deleted sandbox …`); roster `[]`; `code` HTTP 404. Catalog at close: the seed record only.
- Teardown `--check` passed; TERM to server `886908` only; `closed: server, registry, ublk daemon and serve script exited; stock set unchanged (8 tasks)` at 23:17:37Z; launcher `exit=0`. Unit `inactive (dead)`, `Result=success`, cgroup gone, no unit loaded, no experiment process left.
- The eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes, all in the stock unit.
- No code or executable file created. The guest changes were the wrapper's own files under `/opt/aries-freight-direct` of the deleted VM.

## 6. Receipts

Spool `$HOME/f1-native-8e36b2a4cbfc0e2c2188872e89b9ccd5be97c72fa45999ce2366ff4358845195`; list `accounting/SHA256SUMS` (`9b59b2e6569f648809ff0ec9928c380daf247e650e616a58c9fb7213b3592bff`).

| File | SHA-256 |
|---|---|
| `accounting/preflight-wrapper-startup.json` | `b1fbb7128c292964e64ea5ad9a98f0e43b43d7736fee16abe7d10a0d9ce9651a` |
| `accounting/preflight-startup-script.txt` | `8dd0fe15f64abe29d5aacf97019a912bab27361574133205dd76807e68108405` |
| `accounting/preflight-digests.txt` | `6759d45175a9a981c1e21629580b405d9a1996cd391516463083ccccd5787d63` |
| `accounting/preflight-vm.txt` | `d839e47ecb66d1ede28c7d2159c5911ae6ba3dcb15396f5ff75afe96e85c3cd8` |
| `accounting/preflight-nonce.txt` | `c2a363697f1d420671e8a0199b43c80d3ed3f69e3c190a946dd27949e896c136` |
| `raw/pf-pyversion/stdout` | `2a46a30d49053ae1ee95d2c09969fedae92385d22e078cdde954b723873b487c` |
| `raw/pf-isb/stdout` | `f48b6c1290153fa8204b4440ff0264555bd62689c29bb01ee8c558c08c3c1025` |
| `raw/pf-imports/stdout` | `5f2f3221e9c047e6cb73f4a7c598637c33615326c3647aee312c575dc2734e6f` |
| `raw/pf-truetest/stdout` | `9957d603fc088dbdb2c9066e946595683fae1b4704c4623d9b110fbb9e50efe9` |
| `raw/pf-id/stdout` | `5ef391d886d04116cf84b584ae37ef136f83950ab69b7bfb2a6da7506f7b3a57` |
| `raw/pf-procfs/stdout` | `09c0e87b84d77cf3869a8ec64b6f5ea1c0e9300b49848c5db2c95bb5d77d07d7` |
| `raw/pf-staged/stdout` | `887dc76023837ec02058e19795020cc7c15cb5427859a9a740ab927581b45246` |
| `raw/pf-sha-wrap/stdout` | `fe5d3634ed8faf911bd1d599b5c841e09c1d17c52a221160aedbf5706116117a` |
| `raw/pf-sha-verify/stdout` | `c76e685fd3d8f09d97e5af0de16691010395f2b5aa0510479ff39550a2a01420` |
| `raw/pf-calldir/stdout` (listing, stat, receipt) | `48cd61f5c1247c9efec282341f7875de28ef90725b5344905d0dd7a73b59c098` |
| `raw/pf-delete/stdout` | `9b462503588d760d4b017a4add16baffa96653eb87a546babf53ef3b83e7fbbb` |
| `raw/pf-code-after/stdout` (`404`) | `f8bf41177a5f5e808a7ccb648b51080b031f15ca8018d91a576263d6cc626eb6` |
| `scope-serve.log` | `c3e23a5c8c63928b15101c77cb456f2b67a10443e385c1f91b7b64ac2b77063e` |
| `scope-teardown.log` | `6d292e4c68e542135713d3bcc2e196586daa30a1464c6dcd7c6e9ea604c1fd76` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b84a1d86d440362ddf2c5a6377e0393448fe69c8b163f94032` |
| `kit/sha256sums`, `kit/pilot.py`, `kit/trace-wrap`, `kit/scripts/zb-trace/stock/checkpoint.py` | `d8cba41f…`, `4559fa61…`, `15ee17c6…`, `1c23f6fb…` |
