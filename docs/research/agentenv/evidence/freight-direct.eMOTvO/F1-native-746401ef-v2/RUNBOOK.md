# F1 native one-fixture proposal: review only

## 1. Decision

**Local kit frozen. Do not stage or dispatch.** This package proposes F1A `746401ef5be4efc7a8e84c9333d5e5dfde05102d` on one private seed restore. It requires the existing non-PTY `Process/Start` path. It has no replay runner, service launcher, automatic cleanup, or checkpoint operation.

```text
stock:   aenv exec -> Process/Start -> runc exec -> original tool
wrapped: aenv exec -> Process/Start -> runc exec -> F1A -> same tool
                                                  |
                                                  +-> bounded call files
```

Check the [pins and ownership gate](#2-pins-and-ownership-gate), [exact commands](#3-fixture-and-command), [evidence](#4-acceptance-and-refusal), and [abort and cleanup](#5-deadline-abort-and-cleanup). Independent code clearance applies only to local arm64. The [local denial receipt](denied-exec-local.json) shows the corrected diagnostic count and refusal. Installed runtime and raw transport still need verification. Require written tester, reviewer and lead approval for this exact native package before staging or launch.

## 2. Pins and ownership gate

`KIT` is this new package. The target is only the previously authorized native x86 Freight worker. Do not use an old service, VM, kit, approval, or prior roster as proof. The following are expected immutable inputs, not proof of the installed runtime:

| Input | Expected pin |
| --- | --- |
| Source | F1A `746401ef5be4efc7a8e84c9333d5e5dfde05102d`; original experiment `2829c5aec241254d61f322033698ed31526988ba`; stock base `e4b4a5c9362cfdcceb04fc000df314df2b947e0c`. |
| Seed | `01a22655-3ec1-79b1-bdff-6e8f54771b9b`; original 23-file seed manifest document SHA-256 `7d725507213d97ff469c3c1d8d9a9b7f596ccae98a30ec995ead5011ce177170`. |
| Workload and feed | `sha256:f9ffe49f11bcc6e77e33fd1bacd0a60027547526d716575c71e52517ac96daf8`, `sha256:f5975c403f3d3edc43e926ac49a63ea8561f9731ea63366180424380ad952782`. |
| Guest `runc` | v1.5.3, SHA-256 `50dcc0b257d724fe07f3852c2dda52340223f038227c7572644eec870741223e`; absolute guest path `/usr/local/bin/runc` must resolve to the stock invocation. |
| F1A | `strace`, `fixture`, and `verify.py` match the [v2 input manifest](F1A-framing-v2-pins.sha256). Verify `SHA256SUMS`. Use `readelf -h -l -d strace fixture` to check ELF64 x86-64, no interpreter and no dynamic section. Never substitute the earlier tracer or verifier. |

Before staging clearance, require the lead to identify the approved native worker and supply the current expected component manifest. Include the CLI, provider server, VMM, guest kernel, guest base image and platform, guest executor (`envd`), workload and feed images, guest `runc`, and original OCI policy. Historic pins and version strings do not prove the installed bytes. Use only the original isolated service and transport design in a fresh service scope.

After separate clearance, readiness requires all of the following:

1. Freeze the fresh service's PID/start, namespaces, cgroup, private storage and catalog. Use only authorized temporary credentials. Verify an empty provider roster and all 23 seed hashes on independent backing. Verify only the seed catalog record exists. Verify no IPv4 or IPv6 default route and no external event feed.
2. Journal the create intent before invoking the sole detached seed start. Pin a 10,800 s VM lifetime, or return to review if the provider cannot support it. Take `VM` only from the successful launch response; require one canonical ID. A timed-out create, lost response, invalid ID, or different roster is not ownership. Do not choose a VM using its template.
3. Require GET detail for that exact returned ID, `running`, correct seed, and auto-resume disabled. Require the singleton roster to agree. Bind the provider log span for this launch ID to its unique Firecracker API socket. Bind that socket by `SO_PEERCRED`; verify peer `--api-sock`, PID/start, service cgroup and namespace. Retain a pidfd or equivalent held lifetime handle. Bind the guest boot ID and the `runc state` workload and feed init PIDs/start ticks, cgroups and namespaces. Freeze generation `1` against this one launch, not against an old VM.
4. Resolve the actual CLI and guest `runc` paths. Hash them, the provider and VMM executable in held `/proc` identities, and the guest executor executable bound to this boot. Hash the kernel artifact selected by the launch record; check the running boot identity and kernel version separately. Compare the selected architecture manifests and effective rootfs references for the base VM, workload and feed against the expected image manifest. Missing provenance or a mismatch stops readiness.
5. Hash the original OCI config for both roles and compare it with the authorized manifest. Check live UID/GID, capability sets, seccomp mode, `NoNewPrivs`, cgroups, mounts and namespace membership with `runc state`, the bundle and bound `/proc` records. A seccomp status field does not identify the filter; require the original config and its launch binding. Record only hashes or status flags for sensitive fields. Keep original cwd, environment, no TTY and stdin disabled. Verify access to exact tool, tracer, procfs and Python paths under the unchanged policy. Stop on denial or uncertainty; do not modify policy to pass.

Use the reviewed stock `run-pilot.py:39–54` socket lookup and `host_sample.py:71–99` peer-binding logic only. Their source SHA-256 values are `0276e9e538cb7eb800ef35a87afac9642b33be4831070f13242b35826b8fb072` and `62a6cbb025839f95465c89646dc86fbbaada865f611676a51e25f0014e8e5d16`. Do not invoke the stock pilot. Do not take credentials or an authenticated URL from this document.

**Sources:** `F1A-framing-v2-pins.sha256`; `../F1A-framing-v2-handoff.md:14–29`; `../F1-operator-handoff.md`; assembled stock `scripts/zb-trace/stock/{run-pilot.py,host_sample.py,prepare-pilot.sh}`.

## 3. Fixture and command

Use only one fixture series in the owned VM. No source recording calls, schedule changes, pause-guard operations, checkpoint, skip or benchmark. Verify `sha256sum -c SHA256SUMS` from the kit. After clearance, use the provider's existing upload route to place the three pinned files in `/workload/rootfs/opt/freight-f1-$RUN`, where `RUN` is 64 lowercase hex characters from the host. Refuse a pre-existing path. Use directory mode `0700`, binary mode `0500`, and verifier mode `0400`. Do not add a mount. Verify the same files and hashes from inside the running `zb-workload`. Use the existing workload Python for read-only verification; do not assume Python in the outer guest.

The candidate stock CLI path is `/local/zb-study3-stock/cli-bundle/aenv`. It must use the original raw `Process/Start` transport, with no TTY and `stdin=false`. Verify the installed CLI's source-to-binary pin and command options. Confirm the authorized sandbox gateway, `POST /process.Process/Start`, target port `49983`, and `runc` argv array without shell interpolation. Confirm separate binary stdout and stderr, a positive Start, and a normal End with the exact exit code. An RPC error or premature EOF is not an exit. Record only the checks, not authentication headers, credentials or raw frames.

Use a separately approved unwrapped check on the owned VM if the pinned CLI needs runtime confirmation. Use the same non-PTY path, `/workspace` and original UID/GID and environment. The exact original argv is `/bin/bash -c "printf 'A\\000B\\n'; printf 'strace: tool\\000stderr\\n' >&2; exit 23"`. Require the binary replies in the fixture table and normal exit 23. Check the protocol and request options independently; matching output alone does not prove the correct route. Prior text smokes are insufficient. If the approved client cannot expose or establish these properties, stop. The alternative is a ticketed F1-only client for the same endpoint. It does not change the executor or runner.

Use these exact original argv forms. `AENV` is the pinned stock CLI. Use the private service's existing `XDG_CONFIG_HOME`. `BODY` is `late.bash` without its final LF, as produced by command substitution. The relative path `started` belongs only to the empty denial directory.

```bash
ROOT=/opt/freight-f1-$RUN
BODY=$(<"$KIT/late.bash")
fixture=("$ROOT/fixture")
late=(/bin/bash -c "$BODY" f1-late)
STOCK=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload)
WRAPPED=("${STOCK[@]}" "$ROOT/strace" --freight-evidence
         "$ROOT/call-$SEQ-$NONCE" "$NONCE" "$SEQ" 1 --)
DENIED=("$AENV" exec "$VM" runc exec --cwd "$ROOT/deny" zb-workload
        "$ROOT/strace" --freight-evidence "$ROOT/call-7-$NONCE"
        "$NONCE" 7 1 -- "$ROOT/nonexec" mark)
```

After exact approval, set `SEQ` and a fresh unpredictable 64-hex `NONCE` on the host for each call. Use only CLI options whose transport behavior passed verification. Apply the same options in both arms. Set `ARGV` to the shown array plus the table's original argv, or to `DENIED` alone. Pass `ARGV` to the [watchdog command](#5-deadline-abort-and-cleanup). Do not wrap the guest tool with another shell. Use these fixed sequence numbers only as fixture identifiers:

| Seq | Arm | Original argv | Expected |
| --- | --- | --- | --- |
| 1 | stock | `"${fixture[@]}" zero` | Empty streams, normal 0. |
| 2 | wrapped | `"${fixture[@]}" zero` | Same; fresh valid capture. |
| 3 | stock | `"${fixture[@]}" again` | Empty streams, normal 23. |
| 4 | wrapped | `"${fixture[@]}" again` | Same; fresh valid capture. |
| 5 | stock | `"${late[@]}" "$ROOT/late-out"` | Exact binary streams, normal 23, late marker `x`. |
| 6 | wrapped | `"${late[@]}" "$ROOT/late-out"` | Same; successful same-path re-exec, distinct late writer, root exit before late write. |
| 7 | wrapped denial | `"$ROOT/nonexec" mark` | Use `--cwd "$ROOT/deny"` instead of `/workspace`. Nonexec file has the fixture digest and mode `0600`. Empty replies, exit 1, no `started`, no successful exec. Never a qualified capture. See section 4. |

Create only the empty marker directories `late-out` and `deny` before dispatch. Check that every call path is absent. The `late.bash` shell is the original tool, not a trampoline. Full exact bytes: stdout `41 00 42 0a` (4 bytes), stderr `7374726163653a20746f6f6c007374646572720a` (20 bytes); marker `78`. Compare bytes before hashing. Verify sequence 5's child completion and marker. Save its receipt, then remove only that owned marker. Verify the same directory remains empty before sequence 6. This preserves identical tool argv and preconditions. Do not repeat a call to obtain better evidence.

**Sources:** `late.bash`; `../F1A-framing-v2-handoff.md:27–29`; assembled `cmd/aries-agentenv-replay/guest.go:52–66,117–186,189–253`.

## 4. Acceptance and refusal

For each call, log the owner binding, nonce, sequence, argv hash, monotonic issue/first data/terminal/EOF observations where available, and separate exact stdout/stderr byte counts and hashes. The CLI's nonterminal state is not a Codex running reply. Do not infer one from elapsed time. If transport does not expose an event, label it unavailable. Do not replace executor terminal status with a later trace receipt. Keep raw fixture replies only in the private run spool during exact comparison.

For sequences 5 and 6, use the original 12 s tool interval for a separate read-only live identity sample. Use the owned VM's `runc ps --format json zb-workload` and `/proc`, not the provider log's VMM PID as a guest process identity. Identify the tool by its exact fixture argv, unique run path, and executable. For sequence 6, also match the unique tracer by exact nonce argv token and executable hash. Verify the tool is its direct child. Record namespace-local PID and field 22 start ticks for each, and separate outer PID mappings. Verify wrapped task lifetimes against the receipt and recheck the original owner binding afterward. For stock, use a pre-call scoped roster, the expected late marker, and a final scoped roster with no additional task. Do not claim a stock child wait status if the executor did not return it. If the live identity is missed or ambiguous, stop instead of introducing a wait gate, retry, or outer attach.

For each normally completed wrapped call, run the copied verifier via a separate, bounded CLI exec in the same pinned workload, after the original reply. Pass `STATUS` from the independent CLI terminal result. Do not pass a value obtained from the tracer:

```bash
"$AENV" exec "$VM" runc exec --cwd /workspace zb-workload \
    /usr/bin/python3 -B "$ROOT/verify.py" "$ROOT/call-$SEQ-$NONCE" \
    "$NONCE" "$SEQ" 1 "$BOOT" "$ORIGINAL" "$STATUS"
```

Require a single receipt of at most 16 KiB, no diagnostic reply bytes, normal verifier exit, and the same owned boot/generation. The verifier checks the kernel exec stop, exec range, root terminal, task terminal set, drain, digest and byte bounds. Syscall text and diagnostics are each capped at 8 MiB. Do not export raw text. A read-only in-guest check on sequence 6 must show one successful write of one byte to the exact `late-out/late` file by a directly forked task. Require the write after the root terminal and that writer's terminal exit 7. Check the marker independently in each arm for `x` and log observed order. Record delay or delivery-order changes, but fail on altered bytes, normal status, progress, or missing coverage. Verify tracer absence using the previously bound task lifetime, not PID alone. A valid receipt with no independent CLI completion is a refusal.

The copied verifier does not implement the native `/proc` identity sample or the fixture-specific write join. The runbook is not a self-executing packet. Use existing authorized read-only facilities if reviewers verify that they meet the checks. Otherwise propose **F1B — Native fixture receipt adapter** before code. Limit it to this fixture: bind the original `/proc` lifetimes, join the fork/write/exit, and emit bounded sanitized receipts. If needed, include a raw client for the same endpoint. Test stale ownership, missing writer or start evidence, and timeout refusal with mocks. Require written scope and an isolated worktree. No executor, replay runner or tracer changes.

The native denial must return independent normal exit 1 with empty replies and no `started` marker. Check the call identity, `exec 0 0 0`, root wait status 256, and drain with validity false and no file loss. Match the receipt's trace and diagnostic counts against independent bounded reads; require a nonempty permission-denial diagnostic. Compare lengths, not the literal local byte count. Paths and process fields can change it. Verify tracer exit and absence. Store counts, hashes and refusal reasons only. With either absent independent status or observed exit 1, the verifier must refuse. Record the denial as a negative control, never as valid evidence or a ptrace-admission result. The [local receipt](denied-exec-local.json) counted all 131 diagnostic bytes. No permission-relaxation test.

**Sources:** `verify.py:11–38,71–172`; `denied-exec-local.json`; `../F1A-framing-v2-handoff.md:5–12`; `../F1A-tester-framing-v2-746401ef.md:3–15`; `../F1-feasibility.md:6–10`.

## 5. Deadline, abort and cleanup

Use a 900 s host CLI envelope for each operation and a 960 s hard outer watchdog. This does not establish a provider-side deadline. If reviewers require independent RPC deadline enforcement, the existing `Process/Start` seam has `Connect-Timeout-Ms: 900000`; use the approved client alternative in section 3. Do not silently change a tool timeout or the recorded schedule.

Proposed GNU `timeout` command for each fixture call. `ARGV` is the exact CLI argv array from section 3. `OUT` is a new mode `0700` call spool; enable `noclobber` for new outputs. Both watchdogs act on the owned host command scope only, not guest workload tasks. Watch the private `watchdog` file from a separate host session, not one of the reply streams:

```bash
(
    umask 077
    set -C
    timeout --signal=KILL --verbose 960s \
      timeout --foreground --signal=TERM --verbose 900s \
      /bin/bash -c 'exec "$@" 2>&3 3>&-' f1-cli "${ARGV[@]}" \
      </dev/null >"$OUT/stdout" 3>"$OUT/stderr" 2>"$OUT/watchdog"
)
```

The operator must be present for the full call. A watchdog notice, confirmed cancellation, timeout, lost stream, or ambiguous watchdog status never becomes a tool terminal result. A shell commonly reports outer `SIGKILL` as 137; do not rely on that number alone. **On cancellation or timeout, notify the lead immediately with arm, sequence or stage, and the known outcome. Do not wait for CLI exit, cleanup, or another check.** The lead notifies the user. Abort the arm and isolate partial receipts. Do not run the next case. Do not retry. A host watchdog is not proof of guest termination. There is no native cancellation-parity case; F1A already tests local refusal.

On normal completion, verify all scoped tracer/root/descendant tasks and evidence handles are closed. Remove only the exact owned fixture files and directories after bounded review. Verify residue absence and unchanged seed-only catalog. On error, after any required lead notice, make the same positive owner checks before any cleanup. If legitimate descendants remain, let them finish. Do not force normal acceptance or clean up a workload child to achieve a pass. If ownership or drain is uncertain, hold and report the scope. An ambiguous create is not authority to delete.

Before ordinary disposal of the fixture VM, revalidate the launch response ID, service, template, boot/generation, socket/PID/start and roster. Delete only that proven owned VM. Require the held VMM lifetime to show exit, provider GET 404 for that ID, empty roster, unchanged catalog, and closed service scope. Do not infer ownership from a template, a singleton VM, or absence of a different PID. No production action.

**Sources:** `../PLAN.md:14–16`; `../F1-feasibility.md:9–14`; assembled `cmd/aries-agentenv-replay/guest.go:154–175`; stock `scripts/zb-trace/stock/{run-pilot.py:39–54,host_sample.py:71–99}`.
