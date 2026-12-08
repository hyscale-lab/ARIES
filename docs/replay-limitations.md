# Sandbox-call replay limitations

Use the [replay design](design/replayer.md) for the mechanism and
[configuration reference](configuration.md#sandbox-call-replay) for profile fields.
The limits below describe current behavior, not the
[proposed fail-fast policy](design/replayer.md#10-open-questions-and-deferred-features).

## Workload and source limits

- Recording requires `--record-for-replay` before the profile and `hermes-grpc`.
  It supports multiple tasks, repeated IDs, selector expansion, and finite timed
  loops, but not arrival schedules. A loop deadline stops admission, not admitted work.
- Replay selects one occurrence or every occurrence in one recorded run. It runs
  each once, including empty traces. There is no arbitrary subset or merged-run source.
  `benchmark.tasks` supplies the validation catalog, not an occurrence filter.
- Replay forbids new loop iterations, arrival settings, and live model, harness,
  or model-runtime fields. Setup prepares dependencies but does not validate sources.
- Only `hermes-grpc` on Docker or Kubernetes is supported, not SSH, Toolathlon,
  or Apptainer. Caller, bridge, and sandbox need the same backend and private
  attachment; Docker needs one local socket, Kubernetes one namespace.
  The unauthenticated bridge must stay on a trusted private network.
- Sources need private directories (`0700`), regular evidence files (`0600`),
  finalized complete logs, matching benchmark and logical task, and a unique
  parent occurrence. A source grade is optional. Preflight warns if the source
  image or benchmark revision differs from the target or is unverified.
  Incomplete or changed evidence rejects the source. Native replay also rejects
  refused or canceled calls and failed writes.
  Complete admitted non-write failures and nonzero `Exec` exits can be valid expectations.
  Strict preflight also requires historical comparison fields. Disabling
  comparison does not admit incomplete requests or unfinalized evidence.
- Old sources without finalized capture evidence are invalid. Older nonempty
  native sources can omit metadata `run_id` or `occurrence_id` only if every call
  proves the missing binding. Empty sources require both IDs in the metadata.
  Missing captured `Exec` output alone need not invalidate complete response checks.
- Only `Exec`, `Stat`, `ReadFile`, `ReadLines`, and `WriteFile` are supported.
  `Exec` requires the recorded canonical Bash argv and matching shell-neutral workdir.
  Binary or control-bearing request bodies are unsupported, even with raw logs.
  Binary `Exec` output can use base64; read-response bodies are hashed, not retained.

## Harbor conversion limits

This section defines current converter admission. See the
[Harbor replay design](design/replayer.md#94-harbor-conversion-and-replay)
for lifecycle, timing, and cleanup.

- The Python converter supports `terminal-bench/terminal-bench-2-1`. Each
  trial needs `config.json`, `result.json`, and ATIF v1.7 at `agent/trajectory.json`.
  The metadata must agree on identity and supply the agent phase end.
  Agent name is part of trial identity, not a format selector. An optional
  `lock.json` must agree with the trial package evidence. A job input also
  needs a job `result.json` that accounts for every trial directory.
  Transcripts, rollouts, and raw sessions are not alternative inputs.
- Only the initial Codex system and user message-only prefix can have
  timestamps outside the agent phase. Calls, an observation, nonempty
  `extra` fields, or unknown fields end the prefix. The converter checks
  timestamp syntax and keeps all other phase and linkage checks.
- Direct `Bash` needs a complete script and a valid
  `step.extra.cwd`. Replay uses `/bin/bash -c` and preserves the script.
  The converter validates and omits `timeout` and `dangerouslyDisableSandbox`.
  These fields do not change ARIES deadlines or task isolation.
  An explicit `run_in_background: false` requires linked evidence of
  foreground execution.
- Unchecked conversion can retain a Bash request with no linked result only
  if it is the final ATIF request in the trial. A later request still counts
  if the converter omits it. A reported timeout is not required.
  This request provides no evidence of historical dispatch or completion.
- Confirmed background Bash launches are unsupported. The converter does not
  skip them or convert them to foreground calls. If any trial contains an
  unsupported launch, full-job conversion fails and publishes no partial
  output. The converter still omits verified pre-dispatch refusals.
- For every supported Claude `Read`, use `--drop-response-check` for
  conversion and `replay.response_check: false` for replay. The request
  needs an absolute `file_path`. A path-only request uses `ReadFile` with
  `max_bytes=0`. A positive integer `limit` selects `ReadLines`, which
  preserves the requested offset and limit without a line-byte limit.
  An absent `offset` defaults to 1. An explicit `offset` must be a positive
  one-based integer, not `null`. A request with an offset but no limit
  needs linked text evidence that confirms the start and end of the file.
  Replay starts at the recorded offset and uses the largest positive line
  limit to read to the live end of the file, not to the historical line count.
- A path-only or bounded `Read` can lack an observation. A partial result
  or an unchanged-file notice need not prove completion. Only path-only
  reads accept matching image and PDF receipts. The converter does not decode them.
  Linked Read errors remain unsupported. The converter does not retain
  historical Read content.
- A text receipt with `truncatedByTokenCap: true` is supported only for an
  unchecked path-only `Read`. The linked notice, numbered text, rendered
  metadata, and structured result must agree on an incomplete range from
  line 1. It yields a request-only `ReadFile` without a historical outcome
  or a live read limit. The receipt does not prove EOF.
- Other requests need an observation. Each observation must match its call
  ID in the same step. Duplicate IDs, orphan observations, and conflicting
  request or result evidence fail conversion. The converter accepts
  linked Bash results that establish uninterrupted completion or an explicit
  nonzero exit. It does not infer exit zero from a tool success flag or
  treat tool diagnostics as captured process output. If both streams contain
  data, only unchecked conversion accepts them. For ordinary output, the
  linked raw result must equal `stdout + stderr` exactly. For stderr alone, the raw display may
  omit one leading line feed before non-whitespace text. The converter
  preserves the original structured output. This output does not show the
  order of process writes.
  The converter validates descriptive Git metadata for a commit, a push,
  or both. This metadata does not supply an exit code or add a Git operation.
- An unchecked foreground Bash spill needs a linked receipt with agreeing
  streams, preview, destination, and size. Replay writes fresh stdout, not
  historical bytes or stderr. The recorded size does not limit fresh output.
  The destination must be a normalized absolute sandbox path with a stable,
  existing parent directory. Replay rejects symbolic links and nonregular
  targets. The sandbox needs Bash, GNU `dd` with `oflag=nofollow` and
  `conv=nocreat,notrunc` and `status=none`, GNU `stat -c`, `rm`, and GNU `mv`
  with `--no-copy -fT`.
  Both conversion and replay must be unchecked. See the
  [spill publication and cleanup contract](design/replayer.md#foreground-bash-stdout-spill).
- Checked Bash conversion needs both a numeric exit code and captured process
  output. A linked `Exit code N` result can prove a nonzero exit without
  supplying output. Missing output is not empty output. Supported Bash
  receipts lack one of these fields. Read line text and rendered display
  do not supply a byte-exact response fingerprint.
  `--drop-response-check` permits unchecked export. The replay profile needs
  `replay.response_check: false`. The flag does not waive conflicting
  evidence or unsupported operations.
  Only unchecked conversion accepts the Bash metadata hint
  `noOutputExpected: true`. The hint does not establish dispatch or an exit
  code and does not replace or erase observed output.
  Replay still requires a successful RPC and a finalized bridge audit.
  `ReadFile` needs one untruncated header followed by the declared byte
  count. `ReadLines` needs exactly one final summary that matches the stream.
- An ordinary Claude `Edit` needs an absolute path with no empty, `.` or
  `..` components, NUL-free UTF-8 replacement strings, and a nonempty old
  string. The linked structured result must match the request in both modes.
  Replay replaces literal bytes in a regular file. It rejects
  symlinks anywhere on the path, files with hard links, and files with NUL
  bytes. Input, live file, and replacement sizes are each limited to 16 MiB.
  The input bound includes the patch and field separators. The converter
  checks an optional `originalFile` snapshot and its result against the same
  size bounds. It uses the snapshot only as evidence and does not export it.
- Keep the file and all its path components stable during the edit. No
  background process may change them. Replay stages the replacement in
  the same directory, retains its mode, checks the original bytes again,
  and renames the replacement atomically. The check and rename are separate.
  Replay does not preserve the inode or promise to preserve other metadata.
  The sandbox needs Bash, GNU `stat`, `mktemp`, `chmod`, `mv`, `rm`, and `cmp`.
- With `replace_all: true`, replay replaces all non-overlapping matches.
  With `replace_all: false`, an ambiguous match needs a complete ordered
  patch that proves one placement, even if individual hunk contexts repeat.
  A line number alone is not enough. Checked replay needs a patch, not
  rendered success text. A compact patch or multiple hunks can prove one
  literal replacement. Omitted lines between hunks must come from the literal
  request and must not change. In both modes, any supplied patch must agree
  with the live change before replay writes the file. A second placement
  that fits the complete patch prevents publication. Recorded line numbers
  must agree with the placement, but cannot resolve a tie.
  Conversion, preflight, and live matching each limit the additional
  compact or multi-hunk search to 64 MiB of charged work. Conversion and
  preflight charge the Edit input size per candidate. The separate snapshot
  search also charges the snapshot size per candidate. Live matching charges
  the unread search region, old text, and hunk context per scan.
  If the patch is absent, successful edits require the explicit
  comparison opt-out.
  The opt-out does not waive RPC, execution, or write success. Replay does
  not retry an edit when its write status is unknown.
- In either response mode, the converter can recover one linked hunk for
  `replace_all: false` when the displayed byte count change differs from
  the requested change. The `originalFile` snapshot must contain exactly
  one literal old-string match. The snapshot and the exact replacement
  result must fit the size bounds above. For display comparison only,
  change only the first tab at the start of each line to two ASCII spaces.
  Both displayed sides must match at exactly one placement. Recorded
  coordinates must agree with that placement. They cannot select it.
  The recovered hunk must pass the existing exact checks. Export the
  unchanged request and exact hunk, not the snapshot. Replay does not
  normalize whitespace.
- An empty-old `Edit` needs a linked success receipt, matching repeated
  request fields, and consistent success flags. Contradictory linked failure
  evidence prevents admission. The original snapshot must be empty.
  The request needs `replace_all: false`. The result needs one addition-only
  hunk from line 1 that matches the nonempty new string, including its final LF.
  Replay sends those exact bytes through ordinary `WriteFile` and checks
  the accepted byte count. The write can create or overwrite the target.
  This case requires unchecked conversion and replay because there is no
  historical write reply.
- The converter omits a linked `Edit` result only when the ATIF evidence
  confirms the specific unread-file or stale-read refusal before sandbox
  dispatch.
- The converter omits a `Bash` approval refusal in either response mode.
  It requires a linked raw error receipt and matching error flags. A
  supported receipt lists operations that require approval or uses the exact
  `Dangerous rm operation detected:` or `Dangerous rmdir operation detected:`
  heading with a nonempty, single-line target in single quotes. A blank line
  and the exact two-sentence permission rules explanation must follow.
  A later retry uses its own linked dispatch evidence.
- Newer receipt forms require matching repeated request fields, linked raw
  and rendered errors, three true error flags, and the exact result fields
  without a structured tool result. In either response mode, the converter
  omits only the verified refused call.
  These forms cover stale-read `Edit`, the foreground `Bash` sleep guard,
  singular `Bash` approval with a multiline display from the request, `Bash`
  argument rejection with an actual NUL in both the command and the quoted
  receipt value, and a tool lookup refusal with the exact requested name.
  The sleep guard confirms that this request did not dispatch. It does not
  change the status of an earlier background launch. The converter never
  exports a NUL-containing command or makes an unknown tool executable.
- A generic error or rendered output does not establish a refusal. An
  omitted refusal produces no replay request, bridge audit entry, or replay
  result entry.
- The converter omits a standalone Codex `update_plan` call only if the
  complete literal request and linked completion match the supported ATIF
  form. The supported explanation forms display the update result directly.
  They require a literal `explanation` and repeated input and status that
  agree with the request and completion. An explained plan must be the only
  request in its ATIF step. Its step, request, observation, and per-call
  details must use the supported evidence fields. The converter does not run
  JavaScript or omit a request that also calls a sandbox tool.
  Separately recorded sandbox calls, including supported hook commands,
  keep their order and use the same admission rules. This does not establish
  whether an unrecorded hook ran.
- For Codex `0.144.1`, a linked completion can identify some unsupported
  standalone requests: `web__run`, an unexplained plan bound to `r`, and
  an inline Add or Delete capture. These diagnostics identify the recorded
  tool or layout. They do not prove external success, sandbox effects, or
  that the request did not run. The converter still rejects these requests.
- The converter accepts only supported literal layouts for one Codex
  `view_image` call that displays only its returned image. Both recorded
  version fields must be the string `0.144.1`: ATIF `agent.version` and
  Harbor result `agent_info.version`. This checks the recorded Codex
  version, not an image digest. The call requires a standalone agent
  step, matching input and call details, and a linked
  `Script completed` receipt with one PNG or JPEG image reported as
  `high` detail. The converter does not decode the payload or compare it
  with the live file.
  For this form, the path must be a normalized absolute sandbox path
  under 4096 UTF-8 bytes, with at most 255 UTF-8 bytes per component.
  ASCII DEL and whitespace at the start or end of the full path are
  unsupported. Interior spaces and Unicode are allowed. The converter
  preserves the path as recorded. Relative paths, environment selectors,
  and extra operations are unsupported.
  Use `--drop-response-check` and `replay.response_check: false`. Replay
  [reads the whole live file](design/replayer.md#harbor-file-operations)
  without reproducing the image presentation. This read does not use the
  JavaScript runner.
- A Codex `Add File` import needs one literal patch with a single Add in
  the supported `apply_patch` wrapper. The linked result must report `Script completed`
  with the nested `{}` success receipt. The receipt has no comparable write
  response bytes. Use `--drop-response-check` and `replay.response_check: false`.
- In addition to direct display, the converter accepts three exact layouts
  that capture the Add result and display the same binding: `r` on one
  line with a final LF, `result` on two lines with a final LF, or `r` on
  two lines without a final LF. The Add must be the sole request in the
  step. It needs the same-step linked success receipt, the exact repeated
  source, and repeated `completed` status. Replay does not reproduce the
  display.
- The Add File path must be absolute and fit the Linux path length limit.
  It cannot have empty, `.` or `..` components. The converter does not use
  the session directory or another shell call's workdir to resolve it.
  Replay accepts an absent target or a regular file. It rejects symbolic
  links in the target and parent path. Keep the target and all path
  components stable during the call. The checks do not prevent concurrent
  path changes.
- The sandbox needs Bash and `mkdir`. The script reads bounded input before
  it creates missing parents and writes in place. It uses the replay
  sandbox's umask for new paths. An existing hard-link alias sees the new
  bytes. Require a completed `Exec` with exit zero. A timeout or write
  failure can leave new directories or a truncated file. Replay does not roll
  back or retry the write.
- A Codex `Update File` import requires a supported literal `apply_patch`
  wrapper with one Update and one or two bare `@@` chunks. The old lines
  cannot be empty. With two chunks, the old sequences must differ, and
  each replacement must be nonempty and differ from its old sequence.
  A single chunk can still delete lines without a replacement. Both
  recorded Codex versions must be `0.144.1`: ATIF `agent.version` and
  Harbor result `agent_info.version`. The wrapper
  must be the sole request in its agent step and needs
  linked `Script completed` and `{}` success evidence, plus matching
  repeated source and `completed` status. Use `--drop-response-check`
  and `replay.response_check: false`. Relative paths, Move, named or EOF
  anchors, outer waits, other chunk forms, and batches are unsupported.
- Specific completed Codex wrappers that mix a literal patch with plan or
  shell calls are rejected because they have no supported bounded patch
  mapping. The diagnostic does not infer file contents or use a shell
  workdir to resolve a relative patch path.
- In addition to direct display with `const patch`, Update accepts the
  three exact capture-and-display layouts listed for Add above. It also
  accepts two Update-only layouts: bind the literal to `const p` and
  display the awaited result on the next line, or pass the literal directly
  to `apply_patch` and display the awaited result. Both require a final LF.
  All five alternate layouts produce the same single Update operation.
  Replay does not reproduce the display.
- Update requires a stable, existing regular file at an absolute sandbox
  path. Neither the target nor its parents can be symbolic links. The
  sandbox needs Bash, `stat`, `cmp`, and `iconv`. The input and resulting
  file must fit the size bounds. The live file must be UTF-8 text with a
  final LF and no CR or NUL. Missing or ambiguous exact matches fail
  before writing. Replay does not use fuzzy matching.
- Replay writes only the exact chunk splices. If native Codex `0.144.1`
  LF reconstruction would produce different bytes, replay fails before
  writing. It does not trim trailing blank lines. The in-place write
  updates hard-link aliases. A write failure can leave partial contents.
  Replay requires completed `Exec` with exit zero. It does not roll back
  or retry the write.
- Missing, ambiguous, or unsupported evidence stops conversion at the first
  failure. Check stderr for the trial, reason, and call when available.
  A complete ATIF trace with no calls or only verified omissions is valid.
  A missing trace is not.
  The converter does not publish partial output or skip a bad trial.
- Harbor v1 sources are invalid. Reconvert them from the original ATIF.

### Codex shell wrappers

- An unchecked Codex text-output wrapper admits one awaited literal
  `exec_command` followed only by `text(r.output)`. It must be the only
  request in its agent step. The converter checks step metadata, the repeated
  input and `completed` status, and the same-step linked observation.
  The observation must contain a bounded `Script completed` header and
  exactly one text output item, which can be empty. This proves dispatch,
  not historical shell exit, exit status, or byte-exact output.
- The command needs a normalized absolute `workdir` within the Linux path
  length limit. Optional `yield_time_ms` and `max_output_tokens` must be
  unsigned JavaScript safe integers. `login` must be a literal boolean.
  If omitted, ARIES uses `false`; this is not historical evidence.
  Computed values, local waits, extra displays, and extra operations are
  not eligible for this form.
- The occurrence must have no unresolved control that could use this shell.
  The converter checks requests before omissions. It keeps outer cell
  IDs distinct from inner session IDs. Unknown hooks or other operational
  metadata, result consumers, and dependencies on keeping this shell live
  block admission. A control proved to use a different producer does not
  block this shell. Unresolved control stops publication. The converter
  does not fall back to a legacy yielding row.
- A recognized PID-file writer and a later signal or liveness probe of the
  same literal path are `UNPROVEN_WAIT`. The path does not prove process
  identity, file contents at the time of the request, or the control outcome.
  This is not general shell dependency analysis. An unrelated unsupported
  request retains its own source ID and reason. A later control does not
  replace an earlier blocker.
- New verified plain rows use `foreground_wrapper` without
  `covered_observer`. The converter keeps the exact source and target.
  Replay starts the shell once and waits for its fresh exit within the
  existing bounds. Old schema-2 `wrapper` rows retain their yield behavior,
  including the supported conditional empty wait. Native rows do not gain
  this marker.
- The terminal JSON import uses the
  [terminal JSON runner layout](../scripts/harbor-js-runner/README.md#terminal-json-form)
  for one literal `exec_command` followed by `text(JSON.stringify(r));`.
  Only the specified standalone terminal layout accepts a trailing `"tty":false`.
  `tty: true` and `tty` in text-output wrappers remain unsupported.
  For four exact `tty:true` source layouts, a linked, typed live result reports
  `typed_live_shell_requires_foreground_chain_proof`. The completed outer
  wrapper does not prove that the inner shell exited or who owned it.
  The standalone form does not allow a wait or a live inner session.
  The request must be the only one in an agent step. The step needs API
  call and Codex turn IDs.
  One `Script completed` observation and its per-call details must link to
  the request, with exact repeated source and `completed` status.
  Of the expected metrics counters, only `cached_tokens` can be absent.
  The observation's one output item must
  contain a JSON object with exactly the five terminal fields listed in the
  runner contract. The converter validates the field types and values.
  Only the nested output field can contain a decoded NUL. Command and
  source validation do not change.
- Only one exact shell-before-plan form is eligible, and only unchecked.
  It awaits one literal shell, then an independent literal plan update,
  then displays both results. The linked completion must prove a
  terminal shell with exit zero and an empty plan result. The converter
  checks the whole source and matching repeated evidence.
  This must be the last tool request before omissions, not the last step.
  Later non-operational steps remain subject to normal phase checks.
  The converter copies the shell statement byte for byte into one terminal
  JSON wrapper and omits the plan and combined display.
  A separate completed final form displays only shell output and the
  empty plan result. The converter rejects that layout. Shell output does
  not prove shell exit.
- The unchecked plan-before-shell projection accepts only the supported
  literal layouts, including specific forms with a literal `explanation`.
  The plan key spelling must match the layout. The wrapper must await
  a successful plan before it dispatches one literal shell. ATIF
  `agent.version` and Harbor result `agent_info.version` must both be
  `0.144.1` for Codex. The sole request needs matching repeated input and
  `completed` status in its agent step. The linked `Script completed`
  receipt must match the exact display form, including direct terminal
  displays where supported. Typed live or mismatched results are unsupported.
  Replay keeps the exact shell statement and omits the plan and its
  display, not sandbox effects. Unproved hooks, live control or overlap
  dependencies, and other mixed forms remain unsupported.
- The unchecked local observer projection accepts one exact Codex `0.144.1`
  layout. It starts one literal shell and displays its output. The only
  remaining statement conditionally observes that same local session with
  empty input and displays only the observer's output. ATIF `agent.version`
  and Harbor result `agent_info.version` must both be `0.144.1`. The converter
  checks the standalone agent step and the repeated original input and status.
  The linked `Script completed` receipt must contain exactly one text output
  item, which can be empty. See the
  [local observer contract](design/replayer.md#codex-foreground-replay-contract)
  for the replay projection. Unproved control or overlap blocks publication.
  Two-item receipts and other local observer layouts remain unsupported.
  This form does not establish trial or job eligibility.
- For Codex shell-output and local observer forms, an exact linked
  running outer receipt still blocks export. The converter reports
  `outer wrapper is still running; foreground completion is unproved`.
  This receipt proves neither inner shell dispatch nor exit nor a live
  background dependency. The diagnostic adds no replay support.
- Some Codex `0.144.1` fixed-array shell maps get a more specific rejection.
  The converter checks the complete source layout and the linked completion
  receipt. The receipt must have one text item per array position, or one text
  item for the joined display form. The joined display does not establish
  separate member results. The converter does not expand command templates.
  The diagnostic does not establish dispatch, execution order, or exit status.
- A recognized PID-file writer and later signal or probe involving a
  plan-before-shell or local observer projection can block conversion as
  `UNPROVEN_WAIT`.
  The check includes other retained shell routes in source order, whether
  the projection writes the PID or uses it. A shared path does not prove
  a live dependency. An earlier independent blocker retains precedence.
  This does not analyze arbitrary shell dependencies or plan behavior.
- An adjacent pair can use the terminal JSON form without `tty` and with a
  typed live producer result. For this pair, ATIF `agent.version` and Harbor result
  `agent_info.version` must both be `0.144.1`.
  The immediately following agent step must contain one literal
  `write_stdin` with the matching inner session ID, empty input, and a
  linked typed terminal result.
  The poll can only display that result. The producer and observer must
  have ordered phase targets, consistent repeated source, and no extra
  operational metadata. Reject interposed requests, actual input or
  termination, and outer cell waits. An unmatched producer, ambiguous
  session, or unproved effect or result dependency blocks conversion.
  Unknown hook or other unproved operational metadata in later steps
  also blocks conversion, even on steps with no calls or otherwise
  omitted calls. The converter checks this evidence in source order.
  Conversion and preflight reject a later retained target before the
  last covered observer target. An untimed row does not clear this bound.
  The converter emits one `foreground_wrapper` row for the pair.
  The row requires `covered_observer`.
  The source and staged plan bind the original poll ID and target in
  `covered_observer`. Only the poll establishes historical exit. The poll
  is evidence, not a separate call or timing anchor. This rule does not
  establish trial or job eligibility.
- For all wrapper forms, use `--drop-response-check` and
  `replay.response_check: false`. Standalone wrapper and pair producer
  scripts stay unchanged. The encoded wrapper client request is limited to 1 MiB.
  [Wrapper replay](design/replayer.md#codex-wrapper-lifecycle)
  requires Docker with the pinned executables and scripts in the task image.
  Admitting one wrapper does not establish saved-job eligibility.
- The [Codex foreground replay contract](design/replayer.md#codex-foreground-replay-contract)
  describes the approved design. It does not expand current converter support.

## Size and capture bounds

Bounds apply per occurrence unless stated otherwise. There is no fixed parser
call-count limit. The parent-result bound creates a practical occurrence limit.

| Boundary | Bound and effect |
| --- | --- |
| Request capture | 16 MiB per `Exec` stdin or write body. Oversized stdin fails before execution; oversized writes can execute without retained bodies. |
| `Exec` output | 16 MiB each for stdout and stderr. Docker and Kubernetes return an execution error above that bound. |
| gRPC message | 64 MiB per message. Read-response and replay-write chunks use at most 64 KiB; incoming writes need not use that chunk size. Neither is a total read-file limit. |
| Source record | 128 MiB per JSONL line, including JSON/base64 expansion, metadata, and stamps. |
| Audit | 256 MiB combined structured and optional raw audit. Overflow prevents finalization. |
| Collected artifact/source log | 256 MiB each, with manifest, length, and digest checks. |
| Source metadata/parent result | 64 MiB per file. |
| Encoded caller plan | 512 MiB per occurrence, including encoding and shared timing fields. |
| Managed caller launch/status | 1 MiB per file; the plan has its separate bound. |

A successful recording or `replay_ready: true` does not guarantee parser eligibility.
Omitted inputs, oversized writes, failed writes, and other incompatible calls can
fail only when loaded as a replay source. Recording checks do not cover every gap.
Encoded `Exec` capture overflow adds `response-debug-too-large`; after confirmed
isolation, the recording task fails without evaluation. This happens after the
call and its side effects. In replay, that marker alone can leave execution
successful with reduced output evidence. Combined audit overflow is different:
it blocks finalization and confirmed bridge revocation in all execution modes.
Keep audits, run logs, and stderr private; output can contain task data or credentials.

## Fidelity and result limits

- Replay needs stable, synchronized source clocks. Shared scheduling also needs
  synchronized app/caller clocks; timing diagnostics need an aligned bridge clock.
  Exact physical starts, equal-start order, overlap duration, and completion order
  are not guaranteed. Readiness, staging, and network delays can shift starts.
- `execution.concurrency` bounds occurrence owners, not in-flight calls. Replay
  does not reproduce sandbox lifecycle timing, original sandbox counts, or contention.
  It prepares fresh sandboxes, not snapshots; image tags can resolve to different bytes.
  Docker-to-Kubernetes replay is allowed, not guaranteed equivalent.
- Each RPC uses the current task timeout or override, not a recorded deadline.
  There is no application retry, adaptive plan, response injection, speed control,
  pause, or step mode. gRPC transparent retries can still occur before processing.
  Slow calls can extend duration beyond the source's final wait.
- With the default comparison policy, strict native response size, gRPC status,
  `Exec` exit code, and successful write count differences fail an occurrence.
  SHA-only and timing drift remain nonfatal. Diagnostic evidence can be
  `unavailable` without failing replay. Without comparison, RPC errors,
  incomplete `Exec` operations, and short writes still fail.
  See [Harbor response comparison](design/replayer.md#harbor-response-comparison)
  for converted sources.
- Source grades are historical, not new evaluations. No verifier or judge runs.
  Equal bridge responses do not prove equal final filesystem or process state.
  Reused grades cannot hide replay or isolation failure. Run summaries have no
  dedicated replay or drift counters.
- Unconfirmed cleanup stops new admission; admitted peers drain and bounded cleanup
  retries continue. Recovery does not erase the original error or guarantee removal.
  A strict response mismatch alone does not stop admission when cleanup is confirmed.
- Cancellation or timeout does not prove command or background-process termination.
  Caller stop, bridge revocation, and sandbox removal still need positive confirmation.
