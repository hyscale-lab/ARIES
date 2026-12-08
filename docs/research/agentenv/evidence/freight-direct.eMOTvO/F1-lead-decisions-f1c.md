# Lead decisions for F1C and the native F1 run

Date: 2026-11-30. Answers to section 7 of `F1C-operator-handoff.md`.

1. **Launcher text.** Approved by digest after the independent tester and
   reviewer pass: `F1C-scope-serve.sh`
   `fc9de80658ec94b6063129eebff1db8ed776d26e041f2ab22a3b81ddc43050bd`,
   with the two command lines of run plan step 1 (`--check`, then start).
2. **Teardown text.** Approved by digest after the same pass:
   `F1C-scope-teardown.sh`
   `92ce107646d63e162eacce6172d1e491d6912fc82c89201fcc7e6c1946b0735d`,
   with the two command lines of step 28 (`--check`, then close).
3. **Call wrapper.** Approved by digest after the same pass: `F1C-f1cli.sh`
   `1372cfe9d752c95051abbf9225eeb4e77e44e82bda44629352093618bdeb43a5` and
   `F1C-vmm-holder.py`
   `cef391e061a9dfd12be7171bf0b09080cecffc1f235a5c2403ec3e0e95b59e15`.
   The wrapper permits any `aenv` subcommand. The run plan is the only
   permitted sequence of calls. No `push`, `build` or `pack` call is permitted.
4. **`BACKING`.** The seed copy of the earlier pair experiment on the worker:
   `/local/freight-optimistic-pair.zCxOIi/stock/home/snapshot-store/repository`.
   Fallback, only if that path is absent:
   `/local/freight-optimistic-pair.zCxOIi/release-pin/home/snapshot-store/repository`.
   Both were made by `seed.py` as separate inodes from the stock store, with 23
   verified files. The launcher refusal test R4 verifies every hash again. If
   both paths are absent, or any hash differs, stop and return to the lead.
   Never read `/local/zb-study3-stock/pack-watcher`.
5. **`MANIFEST`.** The local file
   `/tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi/parent-seed.json`,
   SHA-256 `7d725507213d97ff469c3c1d8d9a9b7f596ccae98a30ec995ead5011ce177170`
   (verified locally on 2026-11-30). Transfer it to `$SPOOL/parent-seed.json`
   with the kit transfer of step 0. The launcher verifies the digest.
6. **Shared registry data directory.** Accepted by the user on 2026-11-30,
   with the read-only bind. Conditions: inside the private mount namespace of
   the F1 scope, bind the data directory read-only, and bind `/etc/overlaybd`
   read-only. The scope closes if the registry does not start with the
   read-only bind. The F1 scope pushes nothing. No private copy is needed.
7. **Stock record.** Accepted as a process-table read: PID, start ticks and
   command name of each task in the stock cgroup. In the rule "never read,
   change or signal the stock scope", "read" means its files, stores, sockets,
   logs and VM disks. The process table is not one of them.
8. **Scope directory.** Accepted under `/local/zb-study3-stock/` with the
   strict pattern `f1-<64 lowercase hex>` (stock `smoke.sh:11`). The directory
   stays after the teardown as evidence. Its credential file belongs to a
   stopped server.
9. **Credential access.** Accepted as a procedural rule. The operator account
   has unrestricted sudo, so the sudoers restriction of handoff section 5 item 1
   is not in force. The key is in no argument and no output.
10. **Stop on first failure.** Each stop condition of the run plan ends the run.
    On any native cancellation or timeout, the operator ends its run at once
    with the notice as the first line of its report, before any other action.
