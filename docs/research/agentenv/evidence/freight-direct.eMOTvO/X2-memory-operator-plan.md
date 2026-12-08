# X2 memory accounting: operator handoff

Use one fresh systemd service cgroup per arm. Start the unchanged F1 launcher in that cgroup. Start the unchanged X2 pilot in the same cgroup. Run the external accounting meter outside it. This matches the audited resident/OFF process placement. The pinned pilot also starts an internal PSS sampler, as the baseline did. If all samplers must stay outside the cgroup, see the [dispatch blocker](#3-dispatch-blockers).

## 1. Service cgroup and membership

These are proposed worker commands for later approval. No worker check or launch took place. Set `RUN`, `SCOPE`, `SPOOL`, `BACKING`, `MANIFEST`, `KIT` and `MODE` per the approved X2 launch record. Use separate scopes, seed copies and spools in shadow and execute. Set `LAUNCH=$SPOOL/f1c/F1C-scope-serve.sh` and `UNIT=x2-freight-$RUN.service`.

Run the existing launcher `--check` first. Use the baseline systemd form for the actual launch:

```bash
"$LAUNCH" --check "$SCOPE" "$BACKING" "$MANIFEST"
sudo -n systemd-run --quiet --unit="$UNIT" \
  -p MemoryAccounting=yes -p CPUAccounting=yes -p IOAccounting=yes \
  /usr/bin/unshare --mount --net --propagation private \
  /bin/bash "$LAUNCH" "$SCOPE" "$BACKING" "$MANIFEST"
systemctl show "$UNIT" -p MainPID -p ControlGroup -p ActiveState \
  -p MemoryAccounting -p CPUAccounting -p IOAccounting
REL=$(systemctl show "$UNIT" -p ControlGroup --value)
CG=/sys/fs/cgroup$REL
```

Use the launcher journal and the existing freeze checks. Require the exact new unit path `/system.slice/$UNIT`, its active state, and all three accounting properties. The approved stock check applies only to process identities. Run these reads as the approved host-root observer outside the new cgroup:

```bash
test "$REL" = "/system.slice/$UNIT"
test -r "$CG/memory.current" && test -r "$CG/io.stat"
test "$(systemctl show "$UNIT" -p MainPID --value)" = "$(cat "$SCOPE/serve.pid")"
for role in serve server registry ublk; do
  read -r p <"$SCOPE/$role.pid"
  read -r start <"$SCOPE/$role.start"
  test "$(sed 's/.*) //' "/proc/$p/stat" | cut -d' ' -f20)" = "$start" || exit 1
  grep -Fx "0::$REL" "/proc/$p/cgroup" || exit 1
done
! grep -E "^0::$REL(/|$)" "/proc/$$/cgroup"
```

The pilot must join the cgroup before it allocates memory or forks replay children. Joining the mount and network namespaces alone does not move it. After an external sample confirms the frozen server PID and start ticks, use this form. It moves only the new privileged shell. The operator and meter stay outside. Retain the shell PID and start ticks, then `exec` the pilot through the same X1 `nsenter` command. The direct `sudo` path preserves `SUDO_UID` and `SUDO_GID` for receipt handover.

```bash
sudo -n /bin/bash -ec '
  p=$1; start=$2; rel=$3; unit=$4; shift 4
  test "$rel" = "/system.slice/$unit"
  test "$rel" = "$(systemctl show "$unit" -p ControlGroup --value)"
  test "$(sed "s/.*) //" "/proc/$p/stat" | cut -d" " -f20)" = "$start"
  grep -Fxq "0::$rel" "/proc/$p/cgroup"
  printf "%s\n" "$$" >"/sys/fs/cgroup$rel/cgroup.procs"
  grep -Fx "0::$rel" "/proc/$$/cgroup"
  ps -p "$$" -o pid=,comm=
  sed "s/.*) //" "/proc/$$/stat" | cut -d" " -f20
  exec /usr/bin/nsenter -t "$p" -n -m -- "$@"
' x2-pilot "$SERVER_PID" "$SERVER_START" "$REL" "$UNIT" \
  /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" "$MODE"
```

Use the normal 30 s staging interval to check the first VMM. Read `.source_vm` from the pilot result; it is saved before replay. Run the existing socket attribution and peer binding in the private mount namespace, from the external root observer:

```bash
STOCK=$KIT/scripts/zb-trace/stock
VM=$(jq -er '.source_vm' "$KIT/prepared/result.json")
nsenter -t "$SERVER_PID" -m -- env PYTHONPATH="$STOCK" python3 -B -c \
  'import runpy,sys; from pathlib import Path; from host_sample import bind; entry=runpy.run_path(sys.argv[1]); print(*bind(Path(entry["binding"](Path(sys.argv[2]),sys.argv[3])))[2:])' \
  "$STOCK/run-pilot.py" "$SCOPE/server.log" "$VM"
```

The external meter must show that VMM PID/start pair and the pilot in the new cgroup. Join subsequent VMM generations and replay descendants to meter rows. Reject stock, login or external meter members. Do not delay a recorded tool for a sample. Use existing owned cleanup and approved teardown.

**Sources:** `F1C-scope-serve.sh:195–208,240–257,273–340`; `F1C-scope-teardown.sh:54–113`; X1 `pilot.py:42–76,95–100`; `/tmp/opencode/team.lQMPNH/full-stock-shadow-v1/{run.py,service.sh}`.

## 2. Meter pins and reporting

Verify the external one-shot meter at `/local/freight-optimistic-pair.zCxOIi/v2/scope-fence.py` against SHA-256 `bfda302941c44802c8e8b58c415b3c74aa7c846119ef2bac7b2b1ca1c275cfc7`. Its local copy is under `/tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi/v2/`. From the external root observer, use the baseline sample and device commands:

```bash
lsblk -J -o NAME,MAJ:MIN,TYPE,PKNAME
timeout 2s python3 -B "$METER" "$CG" pilot
PYTHONPATH="$KIT/scripts/zb-trace/stock" python3 -B -c \
  'import json,sys; from pathlib import Path; from host_cut import cut; print(json.dumps(cut(*map(Path,sys.argv[1:4]),"periodic",sys.argv[4])))' \
  "$KIT/prepared/out" "$SCOPE/home/snapshot-store/repository" "$CG" \
  01a22655-3ec1-79b1-bdff-6e8f54771b9b
```

The baseline calls both probes in one loop outside the unit, with one-second start cadence. It uses `sleep(max(.01, 1 - elapsed_monotonic_seconds))` and a two-second meter timeout. Start before replay and retain failure rows, brackets, recursive members, and selected device/inode/size sets. Mark the seed-only file scope before `checkpoint-cache-paths.json` appears. Use the selected-file probe for the baseline series. Its cache selection matches the X1 host sampler. The file probe also records allocated bytes. The old baseline `run.py` hardcodes the old workload launcher and cannot drive X2.

The X1 manifest pins the remaining probes. SHA-256 prefixes: `host_cut.py` `d101720b2102`, `host_sample.py` `62a6cbb02583`, `backing_residency.py` `49da1ab74a03`, `callback.py` `18d4bb0062d5`, and `guest-point` `9ebfa528c6f8`. Verify full digests with the cleared X2 manifest. Keep the existing 1 Hz workload VMM series and checked guest points.

- Join guest points by source step and phase, with the ACK, nonce, role and final provider identity checks. Report `MemTotal − MemAvailable` and separate workload and feed `memory.current` in MiB. Compare all common first replies. An absent guest has no sample.
- For host means, integrals and coverage, use brackets wholly inside the replay session. Use adjacent valid midpoints less than 2.5 s apart and no extrapolation. Break at invalid samples, VMM generation/PID/start/state changes, or selected inode-set changes. Use intersections for paired common-clock comparisons. Keep service charge, VMM PSS and file residency separate.
- Keep each device's first and last valid `io.stat` brackets inside the window. Mark missing or reset counters unavailable. Never sum stacked devices. Keep logical snapshot and prefetch bytes separate.
- Use the audited resident and OFF-stock values as historical reference columns. Match X2 shadow with X2 execute only. F1 copies the seed **inside** the measured cgroup. The baseline prepared its private copy before service launch. Record first in-session charge and residency. Do not assume equal file-cache charge or move the provider after launch to try to match it.

**Sources:** Baseline `run.py:3–19`; `scope-fence.py:4–13`; X1 `host_cut.py:6–24`, `host_sample.py:135–184,189–266`; `/tmp/opencode/team.lQMPNH/freight-pair-accounting/DERIVATION.md:18–26`; `/home/user/ntu/AgentENV/freight-snapshot-experiment-report.md:111–129`.

## 3. Dispatch blockers

- Approve the exact systemd and cgroup-join command forms before native use. Verify worker support and membership. The previous X1 approval did not include these accounting commands.
- The standalone meter and file probe are single samples. The only located one-second combined driver also launches an old service. Approve composing the existing probes with the baseline loop, or supply an existing approved periodic driver. No new executable file is necessary.
- The unchanged X1 `run-pilot.py` starts its required PSS sampler as a child. It inherits the pilot cgroup. The audited baseline does the same. The external service/file meter and operator stay outside. If “sampler outside” includes the internal PSS child, hold: no existing option places that child outside. A separately launched sampler would duplicate it.
- The cleared X2 policy pin and independent tester and reviewer decisions are still required. If the external meter or membership witness fails, do not launch the long replay with substitute operator charge.
