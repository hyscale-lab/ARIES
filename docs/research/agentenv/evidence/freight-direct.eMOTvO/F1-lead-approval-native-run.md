# Lead approval: native F1 run

Date: 2026-11-30. Pace: prototype, by instruction of the user. Reviewer: final
clear for all five texts. Tester: pass at revision 3 with 96 mocks and seven
behavioral probes; the final delta check runs in parallel and is not a gate.

## Approved digests

- `F1C-scope-serve.sh` `faa13a3738d3e4a63453dc0056cb7f51356c51762f5c531367d9d01448b01ae4`
- `F1C-f1cli.sh` `e9e013d7668a4052f77f2e691be90f67f97d5c9e1b41fe921526e5d777215080`
- `F1C-vmm-holder.py` `cef391e061a9dfd12be7171bf0b09080cecffc1f235a5c2403ec3e0e95b59e15`
- `F1C-scope-teardown.sh` `92ce107646d63e162eacce6172d1e491d6912fc82c89201fcc7e6c1946b0735d`
- `F1-native-run-plan.md` `f3d873240a7c1c16b8be3dc64a7dbda61e87093ba14d51fce17181baecd05f6d`
- Kit `341992cf35d53a31ef84933565f7b80178406caf15e02bcc9e2fa9524fac0508`
- `join.py` `d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50`
  at `061b257419b6b913c50c05672e734a73678ded51`

## Approved command texts

The whole plan at digest `1a4e0562…` is approved as written, step 0 to step 30.
This includes every `sudo` and `nsenter` use in it. Steps 6 and 9 are root reads
inside the namespaces of the F1 scope only (`peer_bind`, plan lines 330 to 364,
approved in writing). Steps with a lead-approval sentence are approved exactly
as written: step 1 (launcher `--check` and start), step 14 (C1b), step 15
(fallback, only after a step 14 refusal or failure), step 19 (preflight), step
22 (root removal of the stock marker), step 27 (root removal of the fixture
tree, with the path guard), step 28 (teardown `--check` and close).
`realpath -e "$STOCK_HOME"` in the launcher is a path lookup, not a file read.
It is approved. The sudo rule is: sudo only through a command text of this
plan.

Literal values: `RUN=db2bab2c9a5b4ab6d5d04ca42f8b1c4138e2e2fc62b9deff8b1d54550e1492f6`,
`WUID` and `WGID` from step 11, expected `0` and `0`. If `WUID:WGID` is not
`0:0`, stop before step 14 and return to the lead.

## Authorization

The operator executes steps 0 to 30 on the worker now. Rules:

- Stop at the first stop condition. Do not repair, retry or improvise on the
  worker. Report.
- On any native cancellation or timeout, end the run at once, with the notice
  as the first line of the report.
- No call outside the plan.

## Accepted risks

- Launcher line 249: if the server has no child at the instant of the freeze
  record, the scope closes cleanly. Then rerun with the one-line guard.
- `clone3` row shape in the guest: the join refuses. Fail-safe.
- Registry start with the read-only bind: clean close X2.

## Amendment 2

The accepted risk at launcher line 249 fired on the first native attempt:
the scope closed cleanly after a good start, no VM was created, and the stock
scope was unchanged. The lead applied the one-line guard that the reviewer
named (`|| true` on the ublk-child lookup) and set a new `RUN` literal,
because the first scope directory exists. No other change. New digests:
launcher `faa13a3738d3e4a63453dc0056cb7f51356c51762f5c531367d9d01448b01ae4`,
plan `f3d873240a7c1c16b8be3dc64a7dbda61e87093ba14d51fce17181baecd05f6d`,
`RUN=db2bab2c9a5b4ab6d5d04ca42f8b1c4138e2e2fc62b9deff8b1d54550e1492f6`.
Approved by the lead at prototype pace, without a new review round, because
the change is the exact fix the reviewer specified.

## Amendment 3

The second native attempt stopped at step 5b: the wrapper wrote
`OUT/manifest.json` as root with mode 0600 and did not hand it to the caller.
The scope closed by the approved teardown. No VM was created. The stock scope
was unchanged. The lead added `manifest.json` to the hand-over line of the
wrapper, raised the wait window for `serving` from 90 s to 300 s (the seed copy
took about 2 minutes), and set a new `RUN` literal. New digests: wrapper
`e9e013d7668a4052f77f2e691be90f67f97d5c9e1b41fe921526e5d777215080`, plan
`f3d873240a7c1c16b8be3dc64a7dbda61e87093ba14d51fce17181baecd05f6d`, `RUN=db2bab2c9a5b4ab6d5d04ca42f8b1c4138e2e2fc62b9deff8b1d54550e1492f6`.
Standing authority for the operator for the rest of this run, at prototype
pace: it may apply itself and continue with two classes of fixes only:
(a) a file that a root step created and that a later operator step must read:
add it to the hand-over line of the wrapper, or read it through the wrapper as
root; (b) a wait window that is too short for an observed duration: raise it.
It records each fix with the before and after line. Any other failure: stop
and report.

## Amendment 4

Attempts four and five reached B1 and C5. The launcher was fixed for the Unix
socket path limit (scope bound at `/mnt` inside the private mount namespace,
launcher digest `d645d682e4639d11e0c9fca4cfabe655a3c929faaa3e3dd554d1a96480f5ba0b`).
The auto-resume check is dropped: the detail does not expose it. The lead fixed
the `sys.argv` indexing of the C4 and E1 inline scripts (`sys.argv[2]` is the
root, the items start at `sys.argv[3]`). Plan digest `e2142d595dc6c1b36b8dcc82b4e6bec5b9dffed09cb49225c4863ece265c9f27`, `RUN=d97834ae95022de408db8023312847c48c10263156c0b0a4e6be539a4b081cf4`.
Standing authority class (d) for the operator: a clear local bug in an inline
script of the plan that the native output exposes, such as an index, a quote or
a field name: fix it, record it, continue. A fixture call that failed because of
such a bug may be repeated in the same VM after the fix; record it as a repeat.
