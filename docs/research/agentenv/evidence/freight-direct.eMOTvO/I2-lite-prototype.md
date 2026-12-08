# I2-lite — Prototype: direct tool trace in the replay, shadow and skip

**Pace:** prototype, by instruction of the user. The goal is to learn fast if
checkpoint skipping on tool-trace evidence is worth a real implementation.
Smallest change that answers the question. One small test per new piece.

**Dependencies:** F1A tracer at `746401ef5be4`: static amd64 `strace` and
`verify.py` in kit `F1-native-746401ef-v2-rerun-glm54`. Native F1 runs in
parallel. If F1 shows that `ptrace` is denied inside the workload container,
this ticket stops.

**Base:** worktree `/home/user/ntu/aries/.worktrees/freight-optimistic-live-skip`
at `2829c5a`. Make a new branch and a new worktree from it. The assembled stock
tree `S` is `.cache/check-optimistic-census-15s` in that worktree.

## Prototype shortcuts, accepted by the user

- The workload is trusted. Raw tool traces may leave the VM to the host run
  directory.
- A successful `verify.py` receipt for the same call directory, nonce and
  sequence is the tool-start proof. It replaces the `unverified-tool-start`
  refusal.
- No protected channel. Fresh per-call trace directory, separate from stdout
  and stderr.
- Only normally completed calls qualify. A cancellation or a timeout aborts
  the arm and is reported at once.
- Generous finite timeouts. Latency is a result.

## Scope

1. **Trace profile `direct`** in the replay executor overlay. Per tool call,
   build:
   `runc exec --cwd <cwd> zb-workload <ROOT>/strace --freight-evidence <ROOT>/call-<seq>-<nonce> <nonce> <seq> <gen> -- <original tool argv>`.
   The original tool argv, cwd, environment and reply path stay as they are.
   No outer `strace` hook in this profile. The operator stages `strace` and
   `verify.py` into the workload rootfs as in F1, owned by the workload UID.
   Start points: `S/cmd/aries-agentenv-replay/guest.go:52–73,114–156,167–186`
   and the overlay patches in `scripts/snapshot-trace/`.
2. **Evidence per call.** After a normally completed call, run `verify.py` in
   the container with a second `runc exec`, with `STATUS` equal to the CLI
   exit. Export the verifier JSON and the bounded `syscalls` file (at most
   8 MiB) to the host run directory, binary-safe. A failed verifier makes the
   call unusable as evidence. Keep the old effect labels where they exist.
3. **Classifier.** Run the existing tool-only rule on the exported trace
   (`scripts/snapshot-trace/classify.py:258–268,397–459`,
   `live_boundary.py:74–135,248–321`). Accept the tool start only through the
   verifier receipt of the same call directory, nonce and sequence. Keep every
   veto: file operations, successful writable `MAP_SHARED` and
   `MAP_SHARED_VALIDATE`, malformed or truncated evidence. A well-formed
   unknown syscall return alone does not veto; log it.
4. **Shadow mode.** At each Consider boundary, log the verdict and count the
   candidates. Publish as stock. No skip. Start points:
   `S/scripts/zb-trace/stock/checkpoint.py:285–366,389–461,513–562,670–721`
   and `scripts/snapshot-trace/freight-optimistic-live.patch:229–302`.
5. **Execute mode.** On a candidate, and only when the existing independent
   pause, progress and deadline guards permit, release the VM without a
   publication and restore the last published snapshot of the same arm before
   the next tool. Reuse the release and restore mechanism of the fixed call-2
   pilot and the optimistic overlay. Do not rebuild it.

## Tests

One small local test per new piece: the argv construction of the profile, the
binding of the start proof to the call identity, and the verdict path from an
exported trace. No suites beyond that.

## Handoff

`I2-lite-developer-handoff.md` in `/tmp/opencode/freight-direct.eMOTvO`: commit
hash, branch and worktree, a short diff summary, the local test results, the
operator commands for a shadow run and for an execute run, and the list of
things that are not verified.

## Stop

- Native F1 denies `ptrace` in the workload container.
- The existing release and restore mechanism cannot be reused without a
  rewrite.
- A step needs a change to the frozen recording, the schedule or the oracles.

No SSH, worker access, staging, VM launch, checkpoint, skip or push.
