# Read bench: workload identity hold

The local records do not identify a dedicated “read bench.” The [verified pins](#1-records-and-pins) apply to other tests. The [authorization check](#2-authorization-and-status) found no exact command for a new run. No worker access or launch occurred.

## 1. Records and pins

- The AgentENV report identifies Freight Dispatch as Harbor trial `fa1d8385-d7d0-4701-b73e-024703e6b34a`. Its command extract is part of that trial. B5 requires all 15 requests and 61 waits and prohibits a selection of calls. (`/home/user/ntu/AgentENV/freight-snapshot-experiment-report.md:21–25,281–283`; `/home/user/ntu/AgentENV/freight-trajectory-commands.json:1–4,17–35`; `B5-paired-benchmark.md:3–7`.)
- The X1 pilot fixes the source directory to `freight-dispatch-shift` and checks the trajectory and rollout digests. It requires the `/workspace/dispatch` hash and a separate script result hash. The documented native command runs that pilot in `direct-execute` mode in the former X1 scope. Both arms passed the final oracles. Four intermediate replies differed, so the pair is unscored. (`/tmp/opencode/x1-execute.yd81T2/kit/pilot.py:6,14–18,38,76–82`; `X1-matched-execute-scope.md:3–9`; `X1-matched-execute-result.md:3–5,19–23,53–55`.)
- F1 is a tracer qualification fixture without checkpoint or skip. N4 specifies a small release fixture, but its ticket does not identify a read benchmark or give a runnable command. The AgentENV report lists PDF Digest and Biped as historical alternatives with missing runnable inputs. The Fix Git record describes a separate zero-page writer experiment with a mixed recording. (`F1-feasibility.md:1–12`; `N4-native-no-save.md:1–12`; `/home/user/ntu/AgentENV/freight-snapshot-experiment-report.md:175–187`; `/home/user/ntu/AgentENV/fix-git-zero-page-results.md:13–17`.)

**Sources:** The cited AgentENV reports and command extract; the cited F1, N4, B5 and X1 records; the local X1 pilot.

## 2. Authorization and status

Local file-name and text searches covered the AgentENV and freight-direct records and the linked ARIES worktree. The searches did not locate a separate pinned read recording, runner, oracle, or exact command. This result applies to the material checked. The plan requires separate clearance for each exact native input. The F1 approval applies only to its listed commands. The X1 receipt records a completed scope and cleanup. None of these records grants clearance for the unidentified workload. (`PLAN.md:3–5,14–20`; `F1-lead-approval-native-run.md:18–44`; `X1-matched-execute-result.md:53–55`.)

No new tool ran. No run measurements, lifecycle events, or cleanup actions exist for this request.

**Question for the lead:** Which pinned runbook or kit defines “read bench” and its approved disposable run?

**Sources:** Local file-name and text search results; `PLAN.md`; `F1-lead-approval-native-run.md`; `X1-matched-execute-result.md`.
