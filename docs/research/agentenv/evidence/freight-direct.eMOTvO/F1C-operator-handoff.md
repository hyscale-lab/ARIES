# F1C — Operator handoff: scope launcher, call wrapper, lifetime handle, teardown

**Status:** revision 3 of this handoff. It applies the final review
`F1C-review-findings-r2.md` (launcher L1 to L3 and the optional trap move; plan
PL1 and PL2) and the acceptance of the shared registry data directory by the
user (`F1-lead-decisions-f1c.md` item 6). Revision 2 corrected items S1 to S3
and P1 to P9 of `F1C-review-findings-r1.md`. No stop condition occurred. No SSH, no sudo, no worker access, no service start, no
staging and no VM occurred. All work is written text and local checks on this
machine (Linux 6.8.0-149, arm64, Python 3.12.3, uid 1000).

## 1. Files

| File | SHA-256 | Mode | Change |
| --- | --- | --- | --- |
| `F1C-scope-serve.sh` | `599c310d637a17bc7b2af5f7de41439880e8c9547bceabe36e0ec590e8c870c3` | 0700 | [change L1, L2, L3, trap move] new digest. The review cleared `761f4306…`; these four fixes must be in the digest that the lead approves (lead decision 1). |
| `F1C-f1cli.sh` | `1372cfe9d752c95051abbf9225eeb4e77e44e82bda44629352093618bdeb43a5` | 0700 | clear; unchanged (approved, decision 3) |
| `F1C-vmm-holder.py` | `cef391e061a9dfd12be7171bf0b09080cecffc1f235a5c2403ec3e0e95b59e15` | 0700 | clear; unchanged (approved, decision 3) |
| `F1C-scope-teardown.sh` | `92ce107646d63e162eacce6172d1e491d6912fc82c89201fcc7e6c1946b0735d` | 0700 | clear; unchanged (approved, decision 2) |
| `F1C-local-mocks.sh` (harness) | `5ae6941c806704c219bf96d4cb75c0934e3ea91ee941168edfa061dcbe62922d` | 0700 | [change L1, L2, L3, trap move] five new mocks |
| `F1C-local-mocks.out` (harness output) | `aa8a341240b15c220e818f5694619af89b8f40e8039f34a0ca83f9b51b08f050` | 0644 | new run |
| `F1C-plan-checks.out` (plan block checks) | `21ba04a26d3c61de51c1cd988bc8cbd2b04af3a717ed5de269931fa9407867dc` | 0644 | new run |
| `F1-native-run-plan.md` (revision 3) | `c73e476932a3c12cd1a8f8b3917ce2507aa0a89b7a0fb20825d5e94f89cc3c92` | 0664 | [change PL1, PL2, L2, lead] |

All paths are under `/tmp/opencode/freight-direct.eMOTvO`. The kit, the
executor, the replay runner, the tracer, the pinned server, registry, CLI and
seed are unchanged.

## 2. What each file does

### 2.1 `F1C-scope-serve.sh`: start the fresh F1 service scope

- **Shell flags [change L1]:** `set -Eeuo pipefail`. `-E` makes the `ERR`
  trap reach a failure inside a function, so a `STOP` line is logged.
- **Actor:** root on the worker through `sudo -n`, for one fresh scope only
  (`PLAN.md` line 18). The operator calls it by absolute path from an
  unprivileged shell. It elevates itself with the stock line
  `sudo -n unshare --mount --net --propagation private /bin/bash <script>`.
- **Stock design:** `smoke.sh serve` (lines 17–77) and `tb41-service.sh:31–42`.
  The start phase is the `smoke.sh serve` text: fresh `home`, `run`, `tmp`,
  `xdg`; copies of `server-bundle/deps` and `ublk`; the `/etc/overlaybd` mount
  in the private mount namespace; the same exports; a random key
  `openssl rand -hex 24` in `<scope>/xdg/aenv/credentials` mode `0600`;
  `docker-registry serve registry/config.yml`; `server --config
  <scope>/config.toml`; the health loop; the PID file; the `cleanup` trap; the
  `wait`. `config.toml` is a copy of `pack.toml` (`tb41-service.sh:15`).
- **Refusal tests, all before the first change (exit 2):**
  - R1 root, own network and mount namespace, and no shared mount at all
    **[change L2]**: `grep -q 'shared:' /proc/self/mountinfo` refuses.
    `--propagation private` is recursive; the test is defense against a shared
    mount that could propagate the two binds.
  - R2 **[change S3]** scope path is exactly
    `/local/zb-study3-stock/f1-<64 lowercase hex>`, does not exist; its parent
    is a directory and not a symlink. `BACKING` is reduced to its canonical
    path (`realpath -e`) as root before the test. The canonical backing must be
    a directory, not a symlink, and not under the canonical
    `/local/zb-study3-stock/pack-watcher`. The manifest is a regular file, not
    a symlink, with an absolute path.
  - R3 digests of `server` (`19b402c8…`), `pack.toml` (`518a0fbe…`), VMM
    (`cad0cd92…`), kernel (`59397f31…`), the registry binary and config, the
    bundle directories, `/dev/kvm` and `/dev/ublk-control`; the registry data
    directory named in `registry/config.yml` exists.
  - R4 the manifest document digest (`7d725507…`), the template field, exactly
    23 entries, the record in the manifest, clean relative paths, and every
    file hash in the backing (`sha256sum -c`).
  - R5 ports 18762 and 18763 free in the new network namespace.
- **Seed store [change S1]:** `seed_copy` copies the 23 files with the backing
  as its working directory (`( cd "$BACKING" && … cp --parents … )`), into
  `<scope>/home/snapshot-store/repository` (`tb41-arm.sh:21`). The backing is
  read only. The copy is verified again: 23 hashes, exactly 23 files,
  `catalog/records` holds only `01a22655-….json`. A failure is stop X1.
- **Trap order [change trap move]:** the `EXIT`, `INT`, `TERM` and `ERR`
  traps are set before the scope directory is made, so the `EXIT` trap exists
  before the first scope step of all.
- **Read-only binds [change S2]:** inside the private mount namespace, the
  registry data directory (from `registry/config.yml`, the stock base
  directory) is bound with `mount --bind "$d" "$d"` and then
  `mount -o remount,bind,ro "$d"`. `/etc/overlaybd` is bound with
  `mount --bind -o ro`. This scope pushes nothing.
- **Registry start gate [change S2]:** the registry must answer
  `http://127.0.0.1:18762/v2/` within 30 s and must stay alive (stock pattern
  `stage-stock.sh:61–67`). Otherwise stop X2: the scope closes.
- **EXIT trap [change S1]:** the trap exists before the first step that can
  fail after the scope directory exists. An `ERR` trap logs the line of a
  failed command. If the script stops before the server starts, no process of
  the scope remains. The scope directory then stays without `server.pid`
  (lead decision 8). The teardown refuses such a scope by design: nothing
  runs. The operator reports to the lead.
- **Stock scope:** the script opens no file of
  `agentenv-stock-reopen.service`, signals none, changes none. It reads the
  process table only (lead decision 7): PID, start ticks (field 22) and command
  name of each task whose `/proc/<pid>/cgroup` names the stock unit. The record
  is made before any change and after the start, printed to the log as
  `stock-before:` lines, and kept in `<scope>/stock-before.txt`. A difference
  is stop X3.
- **Stops after the start (exit 1, the scope closes):** X3 as above; X4 a
  default route exists (v4 or v6).
- **Freeze record** (read-only, log lines `freeze: …`): server PID, start
  ticks, executable, namespaces, cgroup, digest; registry PID and digests; the
  registry data path and the mount options of its bind (`data-mount=ro`),
  taken from the last mountinfo entry of that path **[change S2, L3]**;
  ublk daemon PID; VMM and kernel digests of the scope copies;
  the credential as a SHA-256, a mode flag and the owner UID; the catalog
  record name, its digest and the store file count; default route counts; the
  listener list; the stock set after the start.
- **`--check`:** the same refusal tests in new namespaces that close at exit.
  No change. It prints `CHECK-PASS`.

### 2.2 `F1C-f1cli.sh`: the one entry point for calls into the scope

Unchanged. Clear in the review. Verbs: `cli ARGV...` (pinned CLI only),
`detail ID` (filtered GET: no token, no key), `code ID` (HTTP status of the
GET), `manifest REPO sha256:DIGEST` (registry manifest). The key is in no
argument and in no output. The RUNBOOK section 5 chain is byte-identical to
RUNBOOK lines 110–117.

### 2.3 `F1C-vmm-holder.py`: the held lifetime handle

Unchanged. Clear in the review. `os.pidfd_open`, start-ticks guard, `held`
line, poll, `exited` line. Read-only. No signal, no wait.

### 2.4 `F1C-scope-teardown.sh`: close the scope

Unchanged. Clear in the review. Verification of PID, start ticks, executable,
scope config and stock records before one `TERM` to the server PID. Wait for
the server, registry, ublk daemon and serve script. Comparison of the stock
process set with the launcher record.

## 3. Checks that ran (revision 3)

| Check | Result |
| --- | --- |
| `bash -n` on `F1C-scope-serve.sh`, `F1C-f1cli.sh`, `F1C-scope-teardown.sh` and the harness | pass, 4 of 4 |
| `shellcheck` | **not installed** on this machine; not run |
| `python3 -B -m py_compile` on a temporary copy of the holder | pass; no `.pyc` next to the file; no `__pycache__` in the deliverables directory |
| `ast.parse(feature_version=(3, 9))` on the holder | pass |
| `F1C-local-mocks.sh` in a temporary directory under `/tmp/opencode`, with the fake `sudo` on `PATH` | **101 pass, 0 fail** (`F1C-local-mocks.out`) |
| Plan: `bash -n` on every Bash block of revision 3, placeholder scan, `ast.parse` 3.9 on every Python block and embedded Python | **33 blocks, 0 failures, no placeholder** (`F1C-plan-checks.out`) |
| Structural: chain block of `F1C-f1cli.sh` equals RUNBOOK lines 110–117 | pass (`cmp`) |

The harness uses a fake `sudo` on `PATH` that records the elevation arguments
and exits with code 77. Nothing ran as root.

## 4. Mock results (new in revisions 2 and 3)

- **L1:** the launcher sets `set -Eeuo pipefail` (text check).
- **L2:** the R1 command `grep -q 'shared:' /proc/self/mountinfo` runs; this
  host has a shared mount, so the form finds one. The worker scope must have
  none.
- **L3:** with three mountinfo entries for one data directory (`rw`, `rw`,
  `ro`), the rule `$5 == d {o=$6} END{print o}` prints `ro,relatime`. The old
  first-entry rule prints the lower `rw,relatime` entry: the fix is needed.
- **Trap move:** the `trap cleanup EXIT` line (322) comes before the scope
  `mkdir` line (326).

- **S1, seed copy from another working directory:** `seed_copy` called with
  cwd `/`: 23 files copied into the store and verified against the manifest
  (`sha256sum -c` passes in the store). A manifest with a wrong hash stops with
  `STOP X1 seed copy does not match the manifest`. A missing backing stops with
  `STOP X1 the seed copy failed`; 0 files in the store.
- **S2, read-only binds and the registry gate:** `bind_readonly` issues exactly
  `--bind D D`, then `-o remount,bind,ro D` (fake `mount` log). The overlaybd
  bind in `start_scope` is `-o ro` (text). `wait_registry` returns 1 for a dead
  registry PID, returns 1 when nothing answers `/v2/` within the loop (the
  caller closes the scope), and returns 0 for an answering registry. The data
  directory is read from `registry/config.yml`.
- **S3, canonical backing and symlinks:** the scope parent as a symlink
  refuses. A backing with a `.` part, a `..` part, or through a symlink into
  the stock home refuses with `R2 backing is inside the stock scope home`. A
  backing outside the canonical stock home passes.
- The 82 mocks of revision 1 pass unchanged (refusals, elevation lines, seed
  check, chain, detail and code with a fake curl, manifest, teardown, holder).

## 5. Properties that need native proof

1. `sudo -n` without a password for the operator. The operator account has
   unrestricted sudo (lead decision 9): "the credential is usable only through
   the wrapper" is a procedural rule.
2. `unshare --mount --net --propagation private` as root, and the `/etc`
   overlay in the private mount namespace (`smoke.sh:20–25`).
3. **[change S2]** The registry starts and answers `/v2/` with its data
   directory bound read-only, and `/etc/overlaybd` bound `-o ro`. The provider
   server starts with `/etc/overlaybd` read-only. If the registry does not
   start, the scope closes: report, do not relax the bind.
4. The provider server starts with a store that holds only the 23 seed files
   and the seed record, and reports `/health` within 45 s.
5. The seed restore from the private store copy needs no other store content.
6. The server spawns `uvm-ublk-daemon` as its child, and the listener list is
   exactly `127.0.0.1:18762`, `127.0.0.1:18763` and `0.0.0.0:9103`.
7. The stock process set does not change during the start, at E2 and at E3.
8. `os.pidfd_open` from the operator account on a root process (no permission
   check on this kernel locally: shown, not proven on the worker).
9. `nsenter -t <server pid> -n -m` as root, and the CLI reaches the provider
   at `127.0.0.1:18763` and the sandbox from inside the scope namespaces.
10. `curl -H @-` on the worker (curl 8.5 of Ubuntu 24.04 or later) and `jq`.
11. The `detail` JSON keys: the template field name, the `auto*` flags, and
    that `aenv list --output json` holds no token. If the roster holds a token,
    the raw files in `$SPOOL/raw/` are sensitive.
12. `runc ps --format json` field names (`processes`, `pid`, `cmd`): confirm
    from the pre-call roster of call 1.
13. The `--api-sock` argument form of the VMM command line (absolute or
    relative); the binding resolves a relative form against the peer cwd.
14. The envd process name in the guest (`envd` by `comm`, or an executable
    path that ends in `/envd`).
15. The tracer evidence file modes in the guest: `0600` for the three files and
    `0700` for the call directory (`freight_evidence.h:58,116`), under the
    umask of the exec'd process.
16. The teardown sequence: the serve script's trap closes the registry after
    the server exits; the ublk daemon exits with the server.
17. The watchdog chain was not executed here through `F1C-f1cli.sh` with the
    pinned CLI. The same RUNBOOK text ran in the rerun mocks
    (`F1-native-v2-rerun-glm54.txt` section 4) and here through `chain_inner`
    with a fake command.
18. **[change S1]** `start_scope` as a whole did not run locally: it needs
    root, the pinned files and `mount`. Its parts `seed_copy`, `bind_readonly`,
    `wait_registry` and `scope_check` ran in the mocks.

## 6. Changes to `F1-native-run-plan.md` (revision 3)

Every place has a marker `[change …]`. The markers of revision 2 stay.

| Item | Change | Place |
| --- | --- | --- |
| P1 | The background branch uses `OUTCLI` and writes `$OUT/cli/rc.txt`; the parent reads `$OUT/cli/rc.txt`. | Step 20 |
| P2 | `TOOLRC=$rc` at the end of step 20. `STATUS=$TOOLRC` in step 24. Every other capture uses `crc` (22 captures changed, plus the prose that reads them). | Section 1, steps 3, 5b, 7, 8, 11, 13–19, 21–24, 27, 28 |
| P3 | The denial tests `$TOOLRC`, not `rc`. | Step 26 |
| P4 | Listener filter: `State ` is excluded; `if grep -vE …; then echo 'stop'; else echo 'listeners as expected'; fi`. | Step 6 |
| P5 | `RUN`, `BACKING`, `MANIFEST` are literals from `F1-lead-decisions-f1c.md`. `RUN` = `ce4a4a9f7433c55b62ec726567cfc6dd41fa7422f198b0aa8ab5d2ec8873122e`. `BACKING` primary and fallback literal; the fallback is used only on `R2 backing is not a directory`. `MANIFEST` = `$SPOOL/parent-seed.json`, transferred in step 0. The worker setup block sets `SPOOL` and `SCOPE`. | Section 1, steps 0, 1 |
| P6 | The D6 command prints `permission-denied-count=` from a bounded read `head -c 4096 diagnostics | grep -c 'Permission denied'`. Step 26 requires 1 or more. | Steps 23, 26 |
| P7 | Step 9 is the function `peer_bind`. Step 28 re-reads the boot and calls `peer_bind` again before the delete; `PEER` and `PEER_TICKS` must be equal. | Steps 9, 28 |
| P8 | Step 9 compares the start ticks of the scope server with `server.start` and its executable with the pinned server. | Step 9 |
| P9 | The clause "BOOT differs from the boot of the seed record" is dropped. `BOOT` is the reference of this launch. | Step 11 |
| S1, S2 | Section 0 names the launcher stops X1 to X4 and the rule for a scope without `server.pid`. Step 1 describes the copy from the backing cwd and the read-only binds. Step 2 requires `data-mount=ro`. | Section 0, steps 1, 2 |
| S3 | Step 1 describes the canonical backing test and the symlink test. | Step 1 |
| Lead | Section 0 adds decision 3 (no `push`, `build` or `pack` call) and decision 10 (stop on the first failure). | Section 0 |
| PL1 | The setup block makes `raw/` only and tests the mode of `$SPOOL` (step 0 made `$SPOOL`). | Section 1, step 0 |
| PL2 | Step 14 prose tests `crc`. The step 20 text names `$OUT/cli/rc.txt`. | Steps 14, 20 |
| L2, lead | Step 1 records the acceptance of the shared registry data directory (item 6), the R1 shared-mount refusal, and the note that `realpath -e "$STOCK_HOME"` is a path lookup named in the approval. | Step 1 |
| Revision note | The plan header names the final review and the two plan fixes. | Header |

## 7. Decisions of the lead (status after `F1-lead-decisions-f1c.md`)

| Decision | Status |
| --- | --- |
| 1 Launcher text | Approved for digest `fc9de806…`. The file changed twice (S1 to S3, then L1 to L3 and the trap move); its digest is now `599c310d…`. **The approval must be given for this digest** and the two command lines of step 1. The approval names that `realpath -e "$STOCK_HOME"` is a path lookup of the stock home entry, not a file read. |
| 2 Teardown text | Approved; file unchanged. |
| 3 Call wrapper and holder | Approved; files unchanged. |
| 4 `BACKING` | Literal in step 1, with the fallback rule. |
| 5 `MANIFEST` | Literal in step 1; transferred in step 0. |
| 6 Shared registry data directory | **Accepted by the user on 2026-11-30**, with the read-only bind. S2 is implemented. No private copy. |
| 7 Stock record | Accepted as a process-table read. Implemented as such. |
| 8 Scope directory | Accepted; it stays after the teardown. A scope without `server.pid` also stays; the teardown refuses it by design. |
| 9 Credential access | Procedural rule; recorded. |
| 10 Stop on first failure | In section 0 of the plan. |

## 8. Limits

- Local arm64 machine only. The worker is x86_64. The shell and Python code
  has no architecture-specific part.
- `shellcheck` did not run (not installed).
- `start_scope` did not run locally (root, pinned files, mounts).
- The scope directory stays after the teardown as evidence, with the credential
  file of a stopped server (mode 0600, root).

## 9. Files of this handoff

- `F1C-operator-handoff.md` (this file)
- `F1C-scope-serve.sh`, `F1C-f1cli.sh`, `F1C-vmm-holder.py`,
  `F1C-scope-teardown.sh`
- `F1C-local-mocks.sh`, `F1C-local-mocks.out`, `F1C-plan-checks.out`
- `F1-native-run-plan.md` (revision 3, after the final review)
