# X2 — Approval for baseline-compatible accounting

Approved for each fresh disposable X2 arm: the exact `systemd-run`, membership, pilot cgroup join, and external probe forms in `X2-memory-operator-plan.md:9–66,70–90`. This approval applies only to the uniquely named new `x2-freight-$RUN.service` and its own files and tasks.

- Use the pinned F1 launcher and X2 pilot with no code changes. If needed, direct the new unit's stdout and stderr to its own private `scope-serve.log` with the systemd `StandardOutput=append:` and `StandardError=inherit` properties. Verify the unit ID and the frozen server PID and start ticks. Only the new pilot shell moves itself into that unit's cgroup. Never move a stock task or the operator login.
- Match the earlier process scope: the pilot's existing PSS sampler stays inside the service cgroup. The external service and file meter, its children, and the operator stay outside. Compose the pinned one-shot probes using the baseline one-second loop. Retain the measured brackets and invalid rows. The loop is operation-only; no repository or executable changes are approved.
- Confirm scope ownership, sampler exclusion, and the server identity before dispatch. Confirm initial VMM membership during the existing setup interval. Use the same accounting in both arms. Record that X2 copies the seed inside the service cgroup, unlike the historical baselines. Do not equate different starting cache charge.
- If an accounting gate fails before replay, hold and report the exact gap. If a sample fails during replay, retain the gap. Do not modify the policy, substitute operator charge, or inject a wait. Use the existing ownership checks and teardown. No additional permission or worker action outside this fresh scope is approved.

This approves the accounting commands. Native dispatch still needs the exact X2 kit and cleared independent tester and reviewer decisions.
