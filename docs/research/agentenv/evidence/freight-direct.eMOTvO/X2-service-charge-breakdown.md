# X2 service charge breakdown: six X2-setup arms

Read-only analysis of the six worker spools on 2026-12-01. No launch, no file created on the worker, no change. Inputs: `accounting/cgroup.jsonl` meter rows (`scope-fence.py`: `memory.current`, `memory.stat`, `memory.pressure`, `io.pressure`, `cpu.pressure`, `cpu.stat`, members with PID, start ticks, command, executable, PSS), `kit/prepared/out/events.jsonl` for the session window, `kit/prepared/out/lifecycle.jsonl` and `host.jsonl` for VMM identities. The analysis ran as one inline command; its JSON output is kept locally at `/tmp/opencode/x2-breakdown-raw.json`.

Arms: warm shadow `bf4d7fea…`, warm execute `947a8a08…`, warm off `1502d660…`, cold shadow `3f5533a6…`, cold off `aa78f836…`, cold execute `bc058315…`.

**Summary.** In every arm the unit charge is page cache. `file` is 94.0% to 94.4% of the charge in the warm arms and 88.5% to 90.6% in the cold arms. Anonymous memory is 137 to 175 MiB and kernel memory 43 to 100 MiB in all six arms. The PSS of all unit processes together is 225 to 303 MiB. The warm-to-cold difference is 97.5% to 99.5% `file`. Tracing changes no memory part: server, registry, runner, pilot, helper and launcher PSS are equal within 2 MiB across traced and untraced arms, and the ublk daemon ranges 51 to 58 MiB with no traced or untraced pattern. Tracing changes CPU, not memory.

## 1. Derivation rules

- Session window: `session_start` to `session_end` of `events.jsonl`, as in the arm reports.
- Valid rows: meter rows with a bracket wholly inside the window. Rows with `unavailable` are invalid and break the series. Every arm has zero failed meter rows.
- Covered mean: trapezoids between adjacent valid midpoints less than 2.5 s apart; no extrapolation to the window edges. Coverage = covered seconds / session seconds. Each series is computed alone; series do not share coverage unless stated.
- Breaks: for the workload VMM PSS, a break at every VMM identity change (PID, start ticks), as in the baseline rule. Other roles are not keyed by identity.
- `memory.stat` values are read in the same meter sample as `memory.current`, but not at the same instant. The residual below measures that.
- Workload VMM identity: the `source_exit` and `restore_ready` events of `lifecycle.jsonl` give the PID and start ticks of each generation and its interval. Cross-check against the internal PSS sampler (`host.jsonl`, status `live`): zero mismatches in all six arms.
- Recorder VMM: identities with status `live` in `host.jsonl` → `recording_vmm`. Pool VMMs: all other `firecracker` members.
- Python helpers: `pilot` is the `python3` member with the pilot PID of `accounting/initial-membership.json`; all other `python3` and `callback.py` members are helpers (run-pilot, host sampler, checkpoint helper, probes).
- Pressure stall: delta of the `total` field (microseconds) between the first and last valid in-session rows; share = delta / session seconds. This kernel (6.8) reports `full` for all three resources.
- CPU: delta of `cpu.stat` between the first and last valid in-session rows; `usage_usec` in CPU seconds; cores = CPU seconds / session seconds.
- Missing or absent values are marked unavailable, never zero. All requested keys exist in these rows; none is unavailable.

## 2. Reproduction check

| Arm | Rows in session | Computed `memory.current` MiB | Published MiB | Difference | Coverage |
|---|---:|---:|---:|---:|---:|
| Warm shadow | 796 | 4,185.39 | 4,185.39 | +0.003 | 99.93% |
| Warm execute | 784 | 3,783.90 | 3,783.90 | −0.001 | 99.98% |
| Warm off | 762 | 4,292.46 | 4,292.46 | +0.002 | 99.92% |
| Cold shadow | 789 | 2,033.82 | 2,033.82 | +0.002 | 99.83% |
| Cold off | 764 | 1,945.16 | 1,945.16 | −0.003 | 99.93% |
| Cold execute | 775 | 1,909.03 | 1,909.03 | −0.003 | 99.88% |

All six arms reproduce. The `memory.stat`, pressure and CPU series use the same rows, so they have the same coverage as this table.

## 3. Partition of the charge (`memory.stat`, covered mean MiB)

The partition is `anon + file + kernel = memory.current`. `kernel` is the kernel total of `memory.stat`; the explicit kernel parts are in section 5.

### Warm arms

| Series | Warm shadow | Warm execute | Warm off |
|---|---:|---:|---:|
| `memory.current` | 4,185.39 | 3,783.90 | 4,292.46 |
| `anon` | 151.8 | 142.9 | 138.1 |
| `file` | 3,937.1 | 3,555.2 | 4,053.2 |
| `kernel` | 95.6 | 84.9 | 100.4 |
| `memory.current − anon − file` | 96.5 | 85.8 | 101.1 |
| `anon + file + kernel` | 4,184.5 | 3,783.0 | 4,291.7 |
| Residual `memory.current − (anon + file + kernel)`, mean bytes | 946,685 | 899,051 | 764,501 |
| Same residual, largest absolute value | 20,340,736 | 4,898,816 | 3,657,728 |
| `file` share of the charge | 94.1% | 94.0% | 94.4% |

### Cold arms

| Series | Cold shadow | Cold off | Cold execute |
|---|---:|---:|---:|
| `memory.current` | 2,033.82 | 1,945.16 | 1,909.03 |
| `anon` | 147.4 | 136.8 | 175.3 |
| `file` | 1,838.7 | 1,761.8 | 1,690.2 |
| `kernel` | 46.8 | 45.7 | 42.6 |
| `memory.current − anon − file` | 47.7 | 46.5 | 43.6 |
| `anon + file + kernel` | 2,032.9 | 1,944.4 | 1,908.1 |
| Residual `memory.current − (anon + file + kernel)`, mean bytes | 958,422 | 814,568 | 1,006,654 |
| Same residual, largest absolute value | 8,548,352 | 7,929,856 | 4,964,352 |
| `file` share of the charge | 90.4% | 90.6% | 88.5% |

Residual statement: the three parts sum to `memory.current` within a mean of 0.76 to 1.01 MB per sample (0.02% to 0.05% of the charge). The largest single-sample residual is 20.3 MB in warm shadow and 5.0 to 8.5 MB elsewhere; it comes from the two reads of one meter sample not being atomic. The remainder `memory.current − anon − file` is equal to `kernel` within 1.1 MiB. So the partition holds within rounding and read skew.

## 4. Requested `memory.stat` keys (covered mean MiB)

Which keys exist in these rows: `anon`, `file`, `kernel`, `kernel_stack`, `pagetables`, `sec_pagetables`, `percpu`, `sock`, `vmalloc`, `shmem`, `zswap`, `zswapped`, `file_mapped`, `file_dirty`, `file_writeback`, `swapcached`, `anon_thp`, `file_thp`, `shmem_thp`, `inactive_anon`, `active_anon`, `inactive_file`, `active_file`, `unevictable`, `slab_reclaimable`, `slab_unreclaimable`, `slab`, and the `workingset_*`, `pgscan*`, `pgsteal*`, `pg*` and `thp_*` event counters. Every requested key exists. None is unavailable.

Overlap: `shmem`, `file_mapped`, `file_dirty`, `file_writeback`, `inactive_file`, `active_file` and `file_thp` are parts of `file` (or of `anon` for the anon lists). `slab_reclaimable`, `slab_unreclaimable`, `slab`, `kernel_stack`, `pagetables`, `sec_pagetables`, `sock`, `percpu`, `vmalloc` are parts of `kernel`. Do not add a part to its total.

### Warm arms

| Key | Warm shadow | Warm execute | Warm off | Part of |
|---|---:|---:|---:|---|
| `shmem` | 0.00 | 0.00 | 0.00 | file (mean 2,758 / 2,456 / 2,193 bytes) |
| `file_mapped` | 58.7 | 55.2 | 52.2 | file |
| `file_dirty` | 1.9 | 1.2 | 1.3 | file |
| `file_writeback` | 0.5 | 0.5 | 0.5 | file |
| `inactive_file` | 3,850.7 | 3,410.0 | 4,008.4 | file |
| `active_file` | 86.3 | 145.2 | 44.8 | file |
| `anon_thp`, `file_thp` | 0.0 | 0.0 | 0.0 | anon, file |
| `slab_reclaimable` | 81.7 | 71.3 | 87.0 | kernel |
| `slab_unreclaimable` | 7.7 | 7.6 | 7.6 | kernel |
| `slab` | 89.4 | 78.9 | 94.5 | kernel |
| `kernel_stack` | 1.6 | 1.6 | 1.5 | kernel |
| `pagetables` | 2.4 | 2.4 | 2.4 | kernel |
| `sec_pagetables` | 0.3 | 0.3 | 0.3 | kernel |
| `sock` | 0.0 | 0.0 | 0.0 | kernel |
| `percpu` | 0.4 | 0.4 | 0.4 | kernel |
| `vmalloc` | 0.8 | 0.7 | 0.6 | kernel |
| Sum of the kernel parts | 94.9 | 84.2 | 99.7 | kernel |
| `kernel` (reported) | 95.6 | 84.9 | 100.4 | — |
| `zswap`, `swapcached`, `unevictable` | 0.0 | 0.0 | 0.0 | — |

### Cold arms

| Key | Cold shadow | Cold off | Cold execute | Part of |
|---|---:|---:|---:|---|
| `shmem` | 0.00 | 0.00 | 0.00 | file (mean 2,668 / 2,134 / 5,021 bytes) |
| `file_mapped` | 60.6 | 53.2 | 91.5 | file |
| `file_dirty` | 1.1 | 0.6 | 1.1 | file |
| `file_writeback` | 0.6 | 0.5 | 0.4 | file |
| `inactive_file` | 1,766.8 | 1,714.3 | 1,581.4 | file |
| `active_file` | 71.8 | 47.5 | 108.8 | file |
| `anon_thp`, `file_thp` | 0.0 | 0.0 | 0.0 | anon, file |
| `slab_reclaimable` | 33.1 | 32.5 | 27.4 | kernel |
| `slab_unreclaimable` | 7.6 | 7.5 | 7.9 | kernel |
| `slab` | 40.7 | 40.0 | 35.3 | kernel |
| `kernel_stack` | 1.5 | 1.5 | 1.6 | kernel |
| `pagetables` | 2.4 | 2.3 | 2.5 | kernel |
| `sec_pagetables` | 0.3 | 0.3 | 0.7 | kernel |
| `sock` | 0.0 | 0.0 | 0.0 | kernel |
| `percpu` | 0.4 | 0.4 | 0.4 | kernel |
| `vmalloc` | 0.8 | 0.6 | 1.4 | kernel |
| Sum of the kernel parts | 46.2 | 45.1 | 41.8 | kernel |
| `kernel` (reported) | 46.8 | 45.7 | 42.6 | — |
| `zswap`, `swapcached`, `unevictable` | 0.0 | 0.0 | 0.0 | — |

The explicit kernel parts are 0.6 to 0.8 MiB below the reported `kernel`; the difference is kernel memory outside those counters. The sum `anon + file + explicit kernel parts` leaves a mean residual of 1.4 to 1.8 MB.

## 5. Per-role PSS (covered mean MiB)

PSS of a process is its anonymous memory plus its proportional share of mapped file pages. The role PSS therefore overlaps the unit's `anon` and `file_mapped` (inside `file`). Role PSS must not be added to the section 3 partition. Presence is the share of in-session meter rows in which the role has at least one member.

### Warm arms

| Role | Warm shadow | Warm execute | Warm off | Presence |
|---|---:|---:|---:|---|
| Provider server | 41.53 | 40.59 | 41.00 | 100% |
| docker-registry | 14.85 | 14.80 | 14.72 | 100% |
| uvm-ublk-daemon | 57.65 | 51.57 | 57.10 | 100% |
| Workload VMM | 229.45 | 232.24 | 223.25 | 29.0% / 27.2% / 21.4% |
| Recorder VMM | 4.01 | 2.47 | 4.15 | 98.7% / 95.0% / 98.4% |
| Other firecracker (pool) | 1.49 | 1.91 | 1.55 | 100% |
| Replay runner | 12.08 | 11.83 | 11.85 | 100% |
| Pilot | 16.08 | 16.11 | 16.14 | 100% |
| Python helpers | 31.38 | 30.87 | 30.60 | 100% |
| Launcher bash | 1.19 | 1.20 | 1.25 | 100% |
| Other (aenv, probes) | 12.96 | 12.91 | 12.18 | 3.1% / 2.4% / 1.4% |
| All members together | 246.56 | 233.92 | 225.42 | 100% |

### Cold arms

| Role | Cold shadow | Cold off | Cold execute | Presence |
|---|---:|---:|---:|---|
| Provider server | 40.93 | 41.62 | 40.54 | 100% |
| docker-registry | 14.66 | 14.89 | 14.75 | 100% |
| uvm-ublk-daemon | 56.50 | 55.95 | 51.33 | 100% |
| Workload VMM | 238.05 | 228.42 | 224.12 | 27.8% / 21.5% / 59.2% |
| Recorder VMM | 4.31 | 4.27 | 2.09 | 98.7% / 98.4% / 95.7% |
| Other firecracker (pool) | 1.39 | 1.37 | 1.37 | 100% |
| Replay runner | 11.75 | 11.78 | 11.97 | 100% |
| Pilot | 16.13 | 16.14 | 16.04 | 100% |
| Python helpers | 31.25 | 30.48 | 30.64 | 100% |
| Launcher bash | 1.22 | 1.26 | 1.23 | 100% |
| Other (aenv, probes) | 12.87 | 12.72 | 12.80 | 3.0% / 1.7% / 2.6% |
| All members together | 243.88 | 225.97 | 302.54 | 100% |

Role details:

- Workload VMM covered seconds: warm 218.07 / 200.06 / 149.09; cold 206.06 / 150.07 / 447.08. The VMM is absent between a checkpoint release and the next restore; cold execute keeps it live for 59.2% of the rows because its six skips restore at once. Largest PSS: 334 to 385 MiB.
- Recorder VMM: present as a small process most of the time (2 to 4 MiB) and grows to 106 to 201 MiB during the startup-pack recording of a publication. Its identities equal the number of publications: 13 / 7 / 14 warm, 13 / 14 / 6 cold.
- Pool VMMs: 1.4 to 1.9 MiB mean, peaks 67 to 127 MiB when the provider primes or reuses a pool VM.
- Fixed roles are equal across all six arms: server 40.5 to 41.6 MiB, registry 14.7 to 14.9 MiB, ublk daemon 51.3 to 57.7 MiB, runner 11.8 to 12.1 MiB, pilot 16.0 to 16.1 MiB, helpers 30.5 to 31.4 MiB, launcher 1.2 MiB.

Where the VMM memory sits. Mean unit `anon` with the VMM present / absent: warm shadow 225.0 / 121.8, warm execute 220.4 / 114.0, warm off 201.8 / 120.8, cold shadow 219.9 / 119.6, cold off 199.3 / 119.8, cold execute 216.6 / 115.2 MiB. Mean unit `file_mapped` present / absent: 158.3 / 18.1, 154.9 / 18.1, 172.9 / 19.6, 169.9 / 18.7, 176.1 / 19.8, 142.3 / 17.8 MiB. So about 80 to 106 MiB of the workload VMM is anonymous and about 125 to 156 MiB is file-backed mapped memory (the prefetched memory pack). The other processes carry 114 to 122 MiB anonymous and about 18 MiB mapped. `shmem` is below 5 KB in every arm.

## 6. Pressure stall over the session

Seconds and share of the session seconds. Counters exist in every row; a zero delta is a measured zero.

### Warm arms

| Resource | Warm shadow | Warm execute | Warm off |
|---|---:|---:|---:|
| Memory, some | 0.033 s (0.004%) | 0.009 s (0.001%) | 0.000 s (0.000%) |
| Memory, full | 0.033 s (0.004%) | 0.009 s (0.001%) | 0.000 s (0.000%) |
| I/O, some | 1.210 s (0.152%) | 1.770 s (0.226%) | 0.377 s (0.050%) |
| I/O, full | 1.205 s (0.151%) | 1.762 s (0.225%) | 0.377 s (0.049%) |
| CPU, some | 0.213 s (0.027%) | 0.220 s (0.028%) | 0.173 s (0.023%) |
| CPU, full | 0.213 s (0.027%) | 0.220 s (0.028%) | 0.173 s (0.023%) |

### Cold arms

| Resource | Cold shadow | Cold off | Cold execute |
|---|---:|---:|---:|
| Memory, some | 0.005 s (0.001%) | 0.000 s (0.000%) | 0.000 s (0.000%) |
| Memory, full | 0.005 s (0.001%) | 0.000 s (0.000%) | 0.000 s (0.000%) |
| I/O, some | 0.486 s (0.062%) | 0.352 s (0.046%) | 0.260 s (0.034%) |
| I/O, full | 0.485 s (0.061%) | 0.351 s (0.046%) | 0.259 s (0.033%) |
| CPU, some | 0.282 s (0.036%) | 0.159 s (0.021%) | 0.394 s (0.051%) |
| CPU, full | 0.282 s (0.036%) | 0.159 s (0.021%) | 0.394 s (0.051%) |

No arm shows memory pressure: the unit never came near a limit (`memory.max` is `max`, `memory.high` is `max`, swap 0).

## 7. CPU time over the session (`cpu.stat` deltas)

| Measure | Warm shadow | Warm execute | Warm off | Cold shadow | Cold off | Cold execute |
|---|---:|---:|---:|---:|---:|---:|
| `usage_usec`, CPU seconds | 546.98 | 497.22 | 442.79 | 490.51 | 392.16 | 456.41 |
| `user_usec`, CPU seconds | 385.13 | 348.75 | 311.82 | 376.65 | 305.92 | 352.82 |
| `system_usec`, CPU seconds | 161.84 | 148.47 | 130.97 | 113.86 | 86.24 | 103.59 |
| Mean cores over the session | 0.687 | 0.635 | 0.581 | 0.621 | 0.513 | 0.589 |
| `nr_periods`, `nr_throttled`, `throttled_usec` | 0, 0, 0 | 0, 0, 0 | 0, 0, 0 | 0, 0, 0 | 0, 0, 0 | 0, 0, 0 |

The unit has no CPU quota, so the three throttling counters stay 0; they are not applicable, not a measurement of throttling.

## 8. What the breakdown shows

**Seed cache.** The warm-to-cold difference is almost all `file`: shadow 2,151.57 MiB less charge, of which 2,098.4 MiB is `file` (97.5%); off 2,347.30 MiB less, of which 2,291.4 MiB is `file` (97.6%); execute 1,874.87 MiB less, of which 1,865.0 MiB is `file` (99.5%). `anon` changes by −4.4, −1.3 and +32.4 MiB (execute keeps the VMM live longer). `kernel` falls by 42 to 55 MiB because `slab_reclaimable` holds the inodes and dentries of the cached files. The dropped seed alone was 2,904 to 2,914 MiB per arm; about 0.6 GB of it is read back by the cold first restore, and the publications of the arm add the rest.

**What is not the seed.** The remaining cold charge is 1,690 to 1,839 MiB of `file` against a selected-file residency of 1,238 to 1,536 MiB. The difference is file cache outside the selected inode set: the `home/deps` and `home/ublk` copies (204 MB), the catalog, logs and the registry, plus files the probe does not select. Anon and kernel together are 180 to 220 MiB.

**Tracing.** Memory does not change with tracing. In the cold state the traced arms measure 2,033.82 (shadow) and 1,909.03 MiB (execute) against 1,945.16 MiB untraced; the PSS of server, registry, runner, pilot, helpers and launcher is equal within 2 MiB across traced and untraced arms, and the ublk daemon is 51.3 to 57.7 MiB in all six; `anon` is 147.4 / 136.8 / 175.3 MiB with the execute arm higher only because its VMM is present for 59% of the rows. The tracer runs inside the guest; on the host it leaves only the small trace export files. Tracing changes CPU and I/O stall: cold shadow 490.51 and cold execute 456.41 CPU seconds against 392.16 untraced (+25% and +16%); warm 546.98 and 497.22 against 442.79 (+24% and +12%). I/O stall is 1.210 and 1.770 s in the warm traced arms against 0.377 s untraced, and 0.486 and 0.260 s in the cold traced arms against 0.352 s.

**Limits.** One run per arm. PSS roles overlap `anon` and `file`; they are a view of the processes, not a partition of the charge. The partition is `anon + file + kernel` within the stated residual. File cache is attributed to the unit because the unit's processes touched the files first; it is reclaimable and not a memory need of the service.
