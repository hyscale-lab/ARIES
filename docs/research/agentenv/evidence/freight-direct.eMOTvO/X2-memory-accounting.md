# X2 — Match the resident and stock memory accounting

The user requests the same memory measures as the audited resident-only and untraced stock runs. This is a measurement requirement, not a change to the replay policy or tracer.

**References:** `/tmp/opencode/team.lQMPNH/freight-pair-accounting/DERIVATION.md:18–26` and `/tmp/opencode/team.lQMPNH/tester-to-lead-resident-native-v2-final-audit.txt:13–29`. The earlier matched launcher at `/tmp/opencode/team.lQMPNH/optimistic-real-freight-pair-v2/run.py:11–18` shows the dedicated systemd cgroup, periodic meter and selected-file probe. Reuse its approach and existing probes, not the earlier launcher or seed as a substitute for X2 pins.

## Before native replay

- Set up a fresh dedicated accounting cgroup for each arm by using existing systemd and launcher commands. Bind it to the verified X2 server PID and start ticks. Check that the provider, registry, VMM and replay processes are in the measured scope as in the baseline. Keep the sampler, operator login and stock service outside. A mount or network namespace by itself does not move a process into a cgroup. Never report the operator cgroup as service memory.
- Start the existing periodic cgroup meter and selected-file probe before replay. Use the same one-second cadence and record the monotonic brackets, process identities, metric scope and inode sets. Use the existing per-VM PSS and checked guest memory probes. Retain the raw accounting receipts, including invalid samples.
- Verify that the memory meter reads `memory.current` from the intended cgroup and can see the server before dispatch. Take a sample after the first VMM becomes live to check that it is also in scope. Use the same scope and instrumentation in shadow and execute. Do not alter the snapshot policy or delay any recorded tool to obtain a sample.

## Report

- Guest Linux use (`MemTotal − MemAvailable`), workload cgroup charge, and event-feed cgroup charge, in MiB. Compare matching phases, especially the 15 first replies. Do not count an absent guest as zero.
- For host service charge, workload VMM PSS, and selected snapshot-file residency, report covered mean MiB, covered integral GiB·s, and session coverage. Use the baseline method: brackets wholly inside the replay session, adjacent valid midpoints less than 2.5 seconds apart, trapezoids with no extrapolation, unchanged process identity/state for PSS, and unchanged observed inode set for residency. For paired common-clock comparisons, use only common covered intervals and give the covered seconds.
- Keep cache, VMM PSS, and service charge separate. Record the selected-file scope. Preserve the cgroup `io.stat` endpoint brackets separately from logical snapshot and prefetch bytes. Identify unavailable counters and coverage gaps. Do not substitute live-only PSS ranges for session means.
- Report the earlier audited resident-only and untraced stock results as reference columns and mark which arms are matched for this experiment. If matching measurement is not possible with the existing tools, identify the exact gap before the long run; do not silently substitute a different metric.
