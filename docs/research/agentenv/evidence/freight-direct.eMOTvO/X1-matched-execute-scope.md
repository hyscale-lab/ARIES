# X1 matched execute: scope transfer

The shadow arm met the gate for an execute attempt. Its scope was closed before the execute transfer. Execute run ID: `bee944dec7efede7fabcebd0ce0b5ff60a595961be7ff706dadb13bd88657ae8`.

The worker received a fresh copy of the exact X1 kit. The checksum manifest matched the shadow manifest `e25fd422…`, and all entries passed. The runner, verifier, launcher, CLI wrapper, teardown and seed manifest matched the shadow pins. The execute spool had no `prepared` directory at transfer. The approved launcher was called for a separate scope and private seed copy.

The launcher passed `--check`, verified and copied the 23 seed files, and started serving at `09:59:38.493136222Z`. The server PID was `820214`, with start ticks `21580057`; registry PID was `820186`, and ublk PID was `820249`. The seed record hash matched shadow. The registry data bind was read-only. There was no default route. The eight stock PIDs and their start ticks matched before and after the launcher ran.

After checking the server PID and start ticks, the operator dispatched `sudo -n nsenter -t 820214 -n -m -- python3 -B "$SPOOL/kit/pilot.py" "$SPOOL/kit" "$SCOPE" "$RUN" direct-execute`. No call was selected or forced by the operator.
