# F1 native gate addendum (lead)

Package: `F1-native-746401ef-v2-rerun-glm54`, SHA256SUMS digest
`341992cf35d53a31ef84933565f7b80178406caf15e02bcc9e2fa9524fac0508`.

This addendum changes no kit file. It corrects and extends section 11 of
`F1-native-v2-rerun-glm54.txt`. The text of section 11 and of the RUNBOOK stays
in force where this addendum is silent. Examples: verify the package again at
each later stage (old 2), one canonical VM ID (old 11), the exact argv forms
(old 14), and the directory mode 0700 with no new mount (old 7). If a statement
here disagrees with section 11, this addendum wins. If a statement here
disagrees with the kit `RUNBOOK.md`, stop and return to the lead. Do not change
the RUNBOOK.

## 1. Status

- Tester: PASS for the digest. See `F1-native-v2-rerun-tester-verdict.md`.
- Reviewer: package bytes and RUNBOOK text are clear. No red finding. 16 yellow
  risks and 4 blue notes. This addendum or the F1B ticket closes each one.
- Lead: approves the digest for native F1 when this addendum passes review and
  F1B passes its independent checks.

## 2. Corrections

1. `e4b4a5c` is not an ancestor of `746401ef`. Only `2829c5a` is. The kit is not
   affected.
2. `verify.py:16` comment gives a wrong value. 263551 is the wait status.
   `(PTRACE_EVENT_EXEC << 16) | SIGTRAP` is 262149. The constant is correct. Do
   not change the file for this.
3. RUNBOOK line 48 shows `A\\000B\\n` and `tool\\000stderr\\n`. The real command
   uses one backslash: `printf 'A\000B\n'` and `printf 'strace: tool\000stderr\n'`.
   Check the reply bytes.
4. The stock `run-pilot.py` on the worker has digest `55e2aa75…`, the blob at
   `e4b4a5c`. Its `binding()` text is the same as that of the assembled `S` copy
   that the RUNBOOK cites. The `S` copy has it at lines 39–54; the worker copy
   has it at lines 31–46. The worker copy is the reference for F1. The stock
   pilot is not invoked.
5. C1 stages four files: `strace`, `fixture`, `verify.py` and `join.py`. RUNBOOK
   line 44 names three. This addendum wins for `join.py`.
6. Lead acceptance of Phase A limits. The stock base tree on the worker has no
   `.git`; its four used files equal the `e4b4a5c` blobs. The CLI binary equals
   the `v0.2.5` release member, and the CLI crate at the tag is identical to the
   reviewed HEAD. A positive Start is established by source review only.
7. Worker-host root for the fresh service scope is not covered by the root
   permission in section 3. The user gave it separately on 2026-11-30: root
   through sudo, for one fresh F1 service scope only. Start it, freeze it, run
   read-only checks inside its namespaces, stop it. Never read, change or signal
   the stock scope `agentenv-stock-reopen.service` or its four VMs. Share no
   home, netns or store with it. Use only the launcher and teardown text that the
   lead approved in writing. The text is ticket `F1C-scope-launcher.md`. Two
   limits, accepted by the user on 2026-11-30: "read" does not cover the
   process table, which the operator reads to prove that the stock scope is
   unchanged; and the image registry data directory of the stock base may be
   served read-only by the F1 scope, through a bind mount inside the private
   mount namespace of the F1 scope. The F1 scope pushes nothing.

## 3. Fixed decisions

- Package: the rerun digest above.
- Deadlines: 900 s host CLI envelope and 960 s outer watchdog, unchanged. No
  extra provider-side RPC deadline. Limits:
  - Inner TERM ends the host client only.
  - The reaction of envd and runc to a client disconnect is not verified. Record
    it as unverified.
  - Fixture guest work ends by itself in about 16 s.
  - On expiry the order is: notify, abort, isolate, owner checks, bounded read
    of guest receipts, then disposal on proven ownership.
  - Disposal is not automatic. Hold and report if ownership or drain is uncertain.
- Gate 18: F1B is required. See `F1B-native-join.md`. The native run starts only
  after F1B passes its independent checks.
- Root commands: the user permits root commands inside the owned disposable VM
  for this experiment, for fixture setup, verification and cleanup. A root
  command changes only what its step names. It does not change the OCI config,
  mounts, seccomp, capabilities or namespaces of the workload. Record each root
  command and its result. The user also permits worker-host root, through sudo,
  for one fresh F1 service scope only, as correction 7 in section 2 states.

## 4. Gate order

Gates 5, 6, 7 and the preflight of gate 8 run commands inside the VM. They must
come after the ownership proof (gate 12). Staging also needs the VM ID from the
launch response.

### Phase A: worker, read-only, no VM

- A1 (old 3). Identify the approved disposable x86 Freight worker.
- A2 (old 4). Record current hashes and launch bindings for: CLI
  `/local/zb-study3-stock/cli-bundle/aenv`, provider server, VMM, guest kernel,
  guest base image and platform, envd, workload image, feed image, guest runc
  `/usr/local/bin/runc`, and the original OCI config for both roles. Compare with
  RUNBOOK section 2. Stop on a mismatch or missing provenance.
- A3 (old 5, host part). Read the original OCI config for the workload: seccomp
  filter rules for `ptrace`, capability sets, `NoNewPrivs`, UID/GID. Read the
  Yama ptrace scope that the guest will use. Read only. Stop on denial. Do not
  change policy.
- A4 (old 8, source part). Review the CLI source and options: no TTY,
  `stdin=false`, exact argv array, no shell interpolation, separate binary stdout
  and stderr, a positive Start, and a normal End with the exact exit code. Record
  the `Connect-Timeout-Ms` header and value. The stock seam sets it only when a
  timeout is configured (`guest.go:167–169`). Keep it equal in both arms. Confirm
  that the CLI does not leave the process group of the caller. If it does, the
  outer group KILL misses it. Stop.
- A5 (old 10). Freeze the fresh service scope: PID/start, namespaces, cgroup,
  private storage and catalog. Use authorized temporary credentials only. Record
  the credential configuration as hashes or flags. Require an empty provider
  roster, all 23 seed hashes on independent backing, a seed-only catalog record,
  no IPv4 or IPv6 default route, and no external event feed.

### Phase B: ownership

- B1 (old 11). Journal the create intent. One detached seed start with a
  10,800 s VM lifetime. Take the VM ID only from the successful launch response.
- B2 (old 12). GET detail, `running`, correct seed, auto-resume disabled. Roster
  agreement. Bind the provider log span to the unique Firecracker API socket by
  `SO_PEERCRED`, with PID/start, cgroup and namespace. Hold a pidfd or
  equivalent. Bind the guest boot ID and the `runc state` workload and feed
  identities. Freeze generation 1.
- B3 (old 13). Compare live UID/GID, capabilities, seccomp, `NoNewPrivs`,
  cgroups, mounts and namespaces with the original OCI config and the authorized
  manifest. Record hashes or status flags only for sensitive fields. Record the
  workload UID and GID as `WUID` and `WGID`. Record whether a user namespace
  remap is in effect.

### Phase C: staging and in-guest readiness, only after B2

- C1. Actor: the operator, on the worker, through the provider's existing upload
  route. Stage `strace`, `fixture`, `verify.py` and `join.py` into
  `/workload/rootfs/opt/freight-f1-$RUN`. Refuse a pre-existing path. The upload
  route writes as its own UID. It does not set the owner that the fixture needs.
- C1b. Actor: the operator, through one root command on the owned VM with the
  existing `aenv exec "$VM" runc exec --user 0:0 zb-workload` route, after B2.
  The command needs the written approval of the lead for its exact text before
  dispatch. The command does only this, and only inside `$ROOT`:
  - Refusal test before any change: `$ROOT` equals `/opt/freight-f1-$RUN`; `RUN`
    is 64 lowercase hex characters; `strace` and `fixture` match their pins. If
    a test fails, change nothing and stop.
  - Create `nonexec` as a copy of `fixture`, mode `0600`.
  - Create the empty directories `late-out` and `deny`, mode `0700`.
  - Set the owner of `$ROOT` and of every entry to `WUID:WGID`.
  - Set the modes: `strace` and `fixture` `0500`; `verify.py` and `join.py`
    `0400`; `nonexec` `0600`; `late-out` and `deny` `0700`; `$ROOT` `0700`.
  The command changes file owner and mode only inside the fixture directory. It
  does not change the OCI config, mounts, seccomp, capabilities or namespaces.
  Record the exact command and its result.
  Fallback, only if the route refuses `--user 0:0` or the command fails: the
  same changes in the outer namespace of the VM, through the same
  `aenv exec "$VM"` route. This is the stock `guest()` pattern in
  `prepare-pilot.sh:82`, with `chmod`, `mkdir` and `chown` at lines 93, 142 and
  149. It needs no `--user 0:0` and no container capability. Use the outer IDs
  from the B2 `runc state` mapping if a remap is in effect. This route is
  broader than container root. It also needs the written approval of the lead
  for its exact text. Do not make a host-side change on the worker:
  `/workload/rootfs` is an image mount inside the VM, and a second writer is not
  permitted. If the fallback also fails, stop and return to the lead. Do not use
  `chmod 777` or an "other" permission bit as a substitute. No new mount, in the
  VM or on the worker.
  Reason: the tracer creates the call directory under `$ROOT`
  (`freight_evidence.h:114,116`). A workload UID without write access gets exit
  125 on each wrapped call, and the one-shot series is lost.
- C2 (old 5, guest part). Verify ptrace admission under the original policy:
  seccomp mode and filter binding, Yama ptrace scope, capability sets,
  `NoNewPrivs`, UID/GID. Read only. Stop on denial. Expected denial signature:
  a diagnostic from the tracer start probe, a nonempty diagnostics file, and a
  verifier refusal. The tracer exits before the tool.
- C3 (old 6). Verify access to the exact paths under the policy: `/bin/bash`,
  `/bin/sleep`, procfs, `/usr/bin/python3` at version 3.9 or later (record the
  version), tracer, fixture, verifier, `join.py`, and the call path parent. Also:
  - File descriptors 0, 1 and 2 are open for the guest process under
    `stdin=false`. The tracer exits 125 on a closed standard descriptor
    (`freight_evidence.h:114`).
  - The workload UID can write `$ROOT` and `late-out`.
  - No TTY. Original cwd and environment.
- C4 (old 7). From inside `zb-workload`, with the workload Python, verify every
  staged entry by hash, mode and owner: `strace`, `fixture`, `verify.py`,
  `join.py`, `nonexec`, `late-out`, `deny`.
- C5 (old 8, preflight). The unwrapped binary check on the owned VM needs the
  written approval of the lead for the exact command before dispatch.

### Phase D: fixture, seven calls in the fixed order

- D1 (old 14). Fixed sequence numbers, fresh 64-hex nonce per call, spool `0700`
  with noclobber, each call path absent before dispatch, no repeated call.
- D2 (old 15). Per call, log owner binding, nonce, sequence, argv hash,
  monotonic observations, and separate stdout and stderr byte counts and hashes.
  Compare bytes before hashing. Label unavailable transport events as
  unavailable. Record reply-order changes and running or terminal response
  changes between the two arms.
- D2b (old 16). Live identity sample for sequences 5 and 6, during the original
  12 s tool interval. Use a separate read-only facility: `runc ps --format json
  zb-workload` and `/proc`. Do not use the provider log's VMM PID as a guest
  process identity.
  - Identify the tool by its exact fixture argv, the unique run path and its
    executable.
  - For sequence 6, also identify the tracer by the unique nonce argv token and
    its executable hash. Verify that the tool is the direct child of the tracer.
  - Record the namespace-local PID and field 22 start ticks of each, and the
    separate outer PID mappings. Verify the wrapped task lifetimes against the
    receipt. Recheck the owner binding after the call.
  - For stock, use a pre-call scoped roster, the expected late marker, and a
    final scoped roster with no additional task. Do not claim a stock child wait
    status if the executor did not return it.
  - If the live identity is missed or ambiguous, stop. Do not add a wait gate, a
    retry or an outer attach.
  - This sample is the only independent binding of the tracer and root
    lifetimes. Without it, both lifetimes are self-reported by the receipt.
  - Sequence 5: verify the child completion and the marker. Save its receipt,
    then remove only that owned marker. Verify that `late-out` is empty before
    sequence 6.
  - Check the marker in each arm for `x` and log the observed order of reply and
    marker (RUNBOOK lines 77 and 85).
- D3 (old 17). Verifier call for each normally completed wrapped call. Source of
  `STATUS`: the `ExitCode` of the End event from the independent CLI result.
  Require agreement with the CLI process exit status. Refuse on disagreement.
  Never pass a value from the tracer. Require a single receipt of at most
  16 KiB, no diagnostic reply bytes, a normal verifier exit, and the same owned
  boot and generation.
- D4 (old 18). Sequence 6 join with `join.py` after the verifier, in the same
  owned boot and generation.
- D5 (old 19). Sequence 7 denial. Require all of these: independent normal exit
  1; empty replies; no `started` marker; `exec 0 0 0`; root wait status 256;
  drain set; validity false; no file loss. Match the trace and diagnostic counts
  of the receipt against independent bounded reads. Require a nonempty
  permission-denial diagnostic. Derive the expected diagnostic length from the
  real tracer path: `len(argv[0]) + 26`. Expect 113 for the RUNBOOK path. Do not
  compare with 131, 192 or 189. Verify tracer exit and absence. With an absent
  independent status, or with observed exit 1, the verifier must refuse. Record
  the denial as a negative control, never as a qualified capture or as a
  ptrace-admission result. Store counts, hashes and refusal reasons only.
- D6. Contamination rule, before each verifier call. List the call directory.
  Reject unexpected files, unexpected owners or modes, and any count mismatch
  with the receipt.

### Phase E: completion, abort, handoff

- E1 (old 20). Normal completion. Verify that all scoped tracer, root and
  descendant tasks and evidence handles are closed. If legitimate descendants
  remain, let them finish. Do not kill a workload child to get a pass. If
  ownership or drain is uncertain, hold and report the scope. Remove only the
  exact owned fixture files. After call 7 and before any removal, re-hash
  `$ROOT`, `strace`, `fixture`, `verify.py`, `join.py` and `nonexec`, and
  re-check their modes and owners. Refuse on a change. Verify residue absence,
  including no `__pycache__` in `$ROOT`, and an unchanged seed-only catalog.
- E2 (old 21). Before VM disposal, revalidate launch response ID, service,
  template, boot/generation, socket, PID/start and roster. Delete only that
  proven owned VM. Require held VMM exit, provider GET 404, empty roster,
  unchanged catalog, closed service scope.
- E3 (old 22). On any native cancellation or timeout: the operator notifies the
  lead immediately with arm, sequence or stage and the known outcome, before
  cleanup or another action. The lead notifies the user without waiting for
  cleanup. Abort the arm. Retain partial evidence, separate from accepted
  evidence. Do not retry without review. The watchdog does not prove that the
  guest stopped.
- E4. F1 handoff. It must contain: package and policy manifests, stock and
  wrapped pairs, identity and negative-control receipts, the evidence-protection
  rationale, teardown proof, and a pass or block matrix.

## 5. Evidence-protection rationale

The workload can write the evidence files, because the workload UID owns the
call directory. The trusted-tool assumption in `PLAN.md` line 14 says that the
Freight fixture does not modify its evidence. The evidence is not tamper-proof.
The workload UID also owns `$ROOT`, `strace`, `verify.py` and `join.py`, because
the tracer must create the call directory under `$ROOT`. The workload can replace
these files after C4. D6 checks the call directory only. E1 re-hashes the entries
after call 7. The rejection rules are D6 and the E1 re-check. Store counts,
hashes and refusal reasons only. Do not export raw trace text.
