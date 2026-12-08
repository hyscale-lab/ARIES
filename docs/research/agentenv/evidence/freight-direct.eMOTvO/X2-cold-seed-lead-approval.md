# X2 cold-seed variant: lead approval

## Purpose

Measure the tracing experiment in the starting state of the original resident-only and OFF-stock runs. Those runs copied the seed before the service started and then dropped the 23 seed files from the page cache (`/tmp/opencode/team.lQMPNH/full-stock-shadow-v1/prepare.py`: `os.fsync` then `os.posix_fadvise(fd, 0, 0, POSIX_FADV_DONTNEED)`). The F1C launcher copies the seed inside the measured cgroup and keeps it cached, which is why the X2 runs start with about 2.9 GB of seed file residency charged to the unit. This approval adds one inline step and no code.

## Approved runs

Up to three, one assignment each, each in a fresh `x2-freight-$RUN.service`, fresh scope and fresh seed copy, in this order: `direct-shadow`, `off`, `direct-execute`.

- Kit for all arms: the control kit `/tmp/opencode/x2-off-kit.aiuGtx/kit` (`sha256sums` `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01`, `pilot.py` `fd7e8a12332fcf7aec82fb3dff5763270653cbb3609c087cc2f154560a381adc`). Its direct modes are identical to the frozen X2 kit (tester and reviewer decisions). One kit pin for the whole set.
- All other pins and forms as in `X2-memory-lead-approval.md` and `X2-untraced-control-lead-approval.md`: same launcher, teardown, seed manifest, meter, systemd unit, pilot cgroup join, external meter and file probe, same one-second cadence, operator and meter outside the service cgroup.

## The added step

Between `serving` and the pilot launch, as the root observer outside the unit, run one inline command: for each of the 23 keys of the frozen manifest, open `$SCOPE/home/snapshot-store/repository/<key>` read-only, call `os.fsync(fd)`, then `os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)`, then close.

- Take one meter sample and one file-probe sample immediately before the command and one of each immediately after. Save all four as `accounting/seed-evict-{before,after}-{service,files}.json` in the spool.
- Required after the command: the unit charge is lower than before, and the selected seed files show no resident bytes. If the seed files stay resident, stop and report; do not launch the replay.
- The command touches only the 23 seed files of the owned scope. It changes no file content.

## Evidence and output

- Record the first in-session service charge and file residency, as in X2.
- State the residual difference from the original setup: the `home/deps` and `home/ublk` copies stay charged inside the unit, where the original setup charged them to the operator who ran the copy. Also state that the original setup dropped the seed before the service started, this one after it started.
- Same accounting and stop conditions as X2: all 15 calls, 61 waits, both oracles, approved teardown, immediate report on any tool or lifecycle cancellation or timeout, on any wrong mode, or on a failed membership check.
- Write `X2-cold-seed-<arm>-result.md` in the plan directory per arm, with results, raw receipt pins, and a like-for-like comparison with the same arm in the X2 setup and with the historical references.
