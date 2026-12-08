# F1C independent tester verdict

**Result: PASS for all file digests and plan checks**

Local checks only. No worker contact or source, plan, or receipt edits.

## Handoff digests

Each digest matches the file named in `F1C-operator-handoff.md`:

| File | Expected SHA-256 | Result |
| --- | --- | --- |
| `F1C-scope-serve.sh` | `fc9de80658ec94b6063129eebff1db8ed776d26e041f2ab22a3b81ddc43050bd` | PASS |
| `F1C-f1cli.sh` | `1372cfe9d752c95051abbf9225eeb4e77e44e82bda44629352093618bdeb43a5` | PASS |
| `F1C-vmm-holder.py` | `cef391e061a9dfd12be7171bf0b09080cecffc1f235a5c2403ec3e0e95b59e15` | PASS |
| `F1C-scope-teardown.sh` | `92ce107646d63e162eacce6172d1e491d6912fc82c89201fcc7e6c1946b0735d` | PASS |
| `F1C-local-mocks.sh` | `511879ba1ec4cf2162ecac80970a4ee7378d28b8b3380cc633bdca51565b0f75` | PASS |
| `F1C-local-mocks.out` | `690f78276ab061a3dab1759831830572d63aea3da175a1ba436d9dc150b13bc4` | PASS |
| `F1C-plan-checks.out` | `1c374f29029155c1b0ddb5c63e07b1eeb9f2bc13128440e8afb86a06c40c98f6` | PASS |
| `F1-native-run-plan.md` | `9cb1267b639337974326ecee2c4274ae557a91e92a19f2606f9b95bd56d7a9c4` | PASS |

## Mock safety and F1C probes

Before running the harness, I confirmed it creates an executable fake `sudo`,
then sets `PATH=$BIN:$PATH`. The tools contain no absolute `sudo` path. The
harness's only `PATH=/usr/bin:/bin` override is for a fake-curl error check; it
does not run a tool or call `sudo`. The fake `sudo` only logs and exits 77.
On this machine, `sudo -n true` failed with exit 1 and `sudo: a password is
required`.

I copied the tools and harness to a private temporary directory. The harness
expects RUNBOOK at a path beside those files, so I also copied that read-only
reference there. I changed only the copied harness's `D` path. The final run
reported **82 pass, 0 fail**. All pass labels matched `F1C-local-mocks.out`
after normalizing the live process count and monotonic timestamps.

The first copied run reported 81 pass and 1 fail because the copied directory
did not yet contain RUNBOOK. The failure was the harness's structural
comparison, not a tool check. I added RUNBOOK to the temporary copy and reran
the harness; the final run passed.

Independent probes passed for scope paths with a doubled slash and a dot
segment, a symlink scope, an existing scope, reused `OUT`, symlink `OUT`, a
sandbox ID with a newline, holder start-ticks mismatch, and teardown
start-ticks mismatch. A copied `f1cli` chain preserved arguments with spaces,
double quotes, an apostrophe, and a literal dollar sign. The probe `sudo`
guard was not called.

The watchdog block inside `F1C-f1cli.sh` matches RUNBOOK section 5 lines
110–117 exactly.

## Run plan revision 2

**Result: PASS**

- `bash -n` passed for all 33 Bash blocks.
- All 6 embedded Python blocks passed `ast.parse` with
  `feature_version=(3, 9)`.
- No placeholder remains in a Bash block.
- Each item R1–R16 and T1–T5 is closed at the place named in handoff section 6.

The private temporary directory was removed after the checks.
