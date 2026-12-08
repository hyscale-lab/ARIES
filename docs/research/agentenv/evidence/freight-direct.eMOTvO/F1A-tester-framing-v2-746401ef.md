# F1A local verdict for lead, developer and operator

**PASS for the requested local corrections** at `746401ef5be4efc7a8e84c9333d5e5dfde05102d`. Both previous framing blockers are closed. Native F1 package review and qualification remain separate. Keep I2 on hold.

All 11 entries in `F1A-framing-v2-pins.sha256` matched. Manifest SHA-256: `9fbb56ae37b7bc9c17b2a8822a1823486f0354eb6829938ea5cfc23a1cefd8f6`. The rebuilt aarch64 tracer passed all seven direct tests. These also retain the first kernel-exec witness, root terminal, reply parity and independent abort checks.

Independent same-count check: I used one fresh successful capture. I kept its receipt, total syscall bytes, initial exec and root terminal fixed. Only the interior rows and PID-column padding changed.

- `-1 EIO (I/O error)` qualified; the equal-length `-1 EIO (I/O erro))` did not.
- `getuid() = 0 <unfinished ...>` followed by an empty same-PID `<... getuid resumed>` did not qualify.
- Repairing the interior at the same byte count qualified again. The repaired rows included a matched read/resume, `? ERESTARTSYS`, `? <unavailable>` and decoded FD annotations. Size alone explains neither refusal.

The forked diagnostic writer control reported `diagnostic file=8388608, receipt=8388608, lost=1`. The limit applies across both writers. A separate denied exec returned 1, produced empty workload stdout and stderr, and created no tool marker. Its 131 diagnostic bytes matched the receipt. It had no successful exec witness. The verifier refused both the independent abort outcome and status 1. Matching diagnostic counts did not turn denial into success.

The static amd64 tracer `d8debd7edd4ddbb4d1e7719f261c31865b1df31d9800872721cc845b759faccf` and fixture `13a4b414f40c6e0a5355852fd04e62182fa8f302cc8a764bb25a4b0c7239da86` were hash-checked, not executed. No x86 framing, forked-writer, denied-exec or Process/Start-through-runc behavior was demonstrated. No source edit, SSH, worker staging or launch.
