# Disposable Freight release-pin comparison

This overlay is not a production release policy. It can discard live VM state.
Use it only in two fresh, isolated services on the same authorized worker.
Keep the stock reference and the source recording independent and unchanged.
Do not apply the shadow-trace overlay or start a tracer for either arm.

## Frozen schedule

Run `stock` first, then `release-pin-unsafe`, once each. The only nomination is
call 2, step 5, in the pinned Freight recording. An archived run had no decoded
path write for that call. That observation can miss effects. It is not live
prediction, pause permission, proof of equivalent work, or a limit on savings.
Report the historical tracer costs separately. Do not subtract them from the
measured arm costs.

Both arms use the actual stock completion check and the same synchronous
workload and event-feed census. A running tool or known background progress
keeps the VM live. The guard also refuses non-leaf role cgroups and distinct
network namespaces. It checks TCP only after it verifies both roles share
one namespace. TCP and TCP6 must both have a valid header and complete,
recognized rows. A valid header-only table has zero connections. Malformed
rows, unknown states, incomplete input, or read failures stop the arm.
The first eligible boundary after live progress publishes.
An invalid census, unknown operation result, or broken lineage stops the run.
The first and final eligible boundaries publish. All other eligible boundaries
also publish except for the one admitted treatment skip.

The treatment first publishes a child at call 1, step 4. Before call 2, stock
restore starts a fresh VM from that child. Before step 5 can release it, the
helper joins the unique, ordered call-1 publication, source exit, and pack
receipts to the seed, committed child, and fresh call-2 VM. It confirms the
current generation and bound VMM identity. It calls native `DELETE` without
issuing a save. It then checks process exit with a pidfd, sandbox absence, and
the catalog for changes. Before call 3 can dispatch, stock restore starts a new VM from
the same child. The child is from this arm, not the stock reference. The next
successful stock publication advances the treatment's own snapshot lineage.

## Build and run

Set `KIT` to this revision's `scripts/snapshot-trace` directory. Use a separate
clean checkout of stock ARIES. Check its full commit ID before applying this
patch. Do not apply the patch to the recording.

```sh
test "$(git rev-parse HEAD)" = e4b4a5c9362cfdcceb04fc000df314df2b947e0c &&
  git diff --quiet HEAD &&
  git apply --check --unidiff-zero "$KIT/freight-release-pin.patch" &&
  git apply --unidiff-zero "$KIT/freight-release-pin.patch" || exit 1
go test -race ./cmd/aries-agentenv-replay ./pkg/replay/harbor
python3 -B -m unittest discover -s scripts/zb-trace/stock
CGO_ENABLED=0 go build -trimpath -o "$OUT/aries-freight-release-pin" ./cmd/aries-agentenv-replay
```

Use the same worker build and stock scripts for both arms. Provide a fresh
private service, PID and storage scope for each arm. Verify actual namespaces,
cgroups, cache paths, parent contents and provider identity independently.
Verify that there is no original, authoritative, or foreign workload VM in
either service. Before restoring the seed, verify the same pinned input and
event feed for both arms. Use only the temporary service credentials at the
stock path. No model credential is needed.

Use the proven operator preparation. The private `PREPARED` directory contains
`restored-id`, `snapshot.txt`, and the verified `roster.json`. The snapshot catalog
must contain only the pinned seed. `OUTPUT` must be a new subdirectory of
`PREPARED`. Use `stock` for the first invocation. Use `release-pin-unsafe` only
after the stock result and treatment build pass independent review.

Use the same census for preparation and replay. With `VM` set to the verified
seed restore ID, collect the preparation roster before either arm starts:

```sh
PROBE=$(PYTHONPATH=scripts/zb-trace/stock python3 -B -c \
  'from checkpoint import FREIGHT_CENSUS; print(FREIGHT_CENSUS)') || exit 1
ROSTER=$(XDG_CONFIG_HOME="$BASE/$SERVICE/xdg" \
  "$BASE/cli-bundle/aenv" exec "$VM" sh -ec "$PROBE") || exit 1
printf '%s\n' "$ROSTER" | python3 -c \
  'import json, sys; print(json.dumps(sys.stdin.read().splitlines()))' \
  > "$PREPARED/roster.json"
```

The roster has two role rows and one TCP row. Each role row has the name,
init PID, cgroup path, process count, thread count, leaf status, and namespace.
Do not reuse the earlier five-field roster.

```sh
STOCK_REPLAY_BINARY="$OUT/aries-freight-release-pin" \
  python3 -B scripts/zb-trace/stock/run-pilot.py \
  "$PREPARED" "$OUTPUT" --base "$BASE" --service "$SERVICE" \
  --tb41-dir "$SOURCE" --checkpoint --freight-disposable-arm "$ARM"
```

Do not use `--deep`, `--socket`, a helper-replacement shim, guest counters, or
guest pack census. The `BASE` directory contains the stock `cli-bundle/aenv`.
The guard uses a synchronous census only at otherwise eligible boundaries. It
does not establish arbitrary descendent, shared state, or future progress safety.
Capture the prepared scope, setup meters, final oracle, cleanup, and retained
storage horizon outside this launcher. Stop the arm on an uncertain release,
publication, or restore. Keep its receipts. Do not retry from the stock arm
or from an older generation.

## Sacrificial three-call preflight

Use a separate approved service and scope for each arm. Add
`--freight-prefix-only` to the preceding command with `ARM=stock` first.
Get independent approval of the stock prefix before `ARM=release-pin-unsafe`.
The source pair is unchanged. The memory gate is separate.

The host stops after the actual terminal reply to call 3. It does not
checkpoint that boundary or submit call 4. If call 3 does not return a terminal
reply, the run fails. The helper audits exactly three requests, dispatches and
replies, and two fresh restores. Stock must publish a distinct call-2 child
and restore it before call 3. Treatment must release call 2 without publishing
and restore its own call-1 child before call 3. Success requires
`replay_prefix_end` in `events.jsonl`,
`freight_prefix_audited` in `lifecycle.jsonl`, and `prefix-sandbox-id`. Use that
ID for scoped cleanup. If the prefix fails, preserve its receipts and use
the verified launch and `restore_created` IDs for cleanup.

The prefix does not run final inspection or the artifact oracle. It does not
emit a full-session end receipt and does not qualify for a workload score.

## Receipts and comparison

- `events.jsonl` retains the pinned source, waits, tool requests, dispatch,
  first replies, passive completion, and `session_start` and `session_end`.
  For both arms, subtract `checkpoint_consider_begin` from
  `checkpoint_consider_end` at the same step for the full host guard interval.
  It includes the completion check, helper startup, and any guest census.
  Keep the first running reply distinct from passive exit. The receipt can
  expose raw tool output. Keep it private and export sanitized hashes and status.
- `lifecycle.jsonl` includes `freight_boundary` for each considered tool group.
  It records the arm's current snapshot ID, source VM, admission result,
  nomination basis, and Python-only membership lookup duration (`lookup_ns`).
  That duration excludes the Go guard, helper startup, and guest census.
  A `checkpoint` decision is not proof of publication. Join it to `published`, `source_exit`, and
  `pack_built` to establish a stock publication and its snapshot byte counts.
  For a skip, require `freight_skip_complete`, source exit, and zero snapshot
  bytes. Do not synthesize a pack for the second restore of the call-1 child.
- `freight_operation_begin` and `freight_operation_end` bound each helper
  operation. `freight_api_begin` and `freight_api_end` bound the mutating API
  requests. All use host monotonic time. Join `restore_created`, `restore_ready`
  and `freight_restore_audited` to verify the generation and replacement VM.
  Join the tool restore before dispatch. Keep `inspection` and the artifact
  hash operation after `session_end` out of measured session totals.
- `host.jsonl` reports identified VMM PSS and private snapshot file residency.
  Use external host fences and the actual cgroup samples for memory and I/O.
  Report missing intervals as unknown. PSS, cache residency, and service
  memory charge overlap. Do not add them. Stock differential snapshot bytes
  exclude the startup pack; report its descriptor size separately. Do not
  equate logical snapshot bytes with physical I/O.
- `output.sha256` hashes `/workspace/dispatch`. The pinned expected hash is
  `c9b3af973c3ae78b1f16e9a84066676136d6c62a6d1206ee260cabded38f6363`.
  `freight_oracle_end.execution_ok` reports command completion.
  `artifact_matches` reports an exact path and digest match.
  `ok` requires both. A wrong digest fails the arm and leaves the receipt.
  Require the independent operator oracle too. The stock launcher does not
  run an upstream grader.

The independent tester must join all 15 requests, dispatches and replies, all
61 waits, the passive progress receipt, feed evidence, publications, exits,
restores, and both final oracle results. Preserve the first unequal observation
across arms, even if the final artifact matches. If work diverges or storage
scope is unknown, report measured resource costs only as diagnostic evidence.
Do not claim equivalent-work savings or a safe release policy.

In the local stateful control, all tool exits match. The stock continuation
produces `23` and the treatment produces `13`. This tests state loss in the
fixture. It is not a claim of Freight divergence.
