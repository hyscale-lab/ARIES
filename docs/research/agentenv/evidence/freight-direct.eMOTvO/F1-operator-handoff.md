# F1 operator handoff: blocked before native execution

## 1. Decision

**Do not stage or run F1. I2 is not ready.** The pinned execution path does not provide a verified protected evidence channel to an in-container tracer. A same-UID path failed a local replacement control. The local `strace -f` control also delayed root status until a background child exited. With `-DDD`, root status came early, but the reply pipes stayed open until child exit.

```text
Stock:    Process/Start -> runc exec -> original tool -> existing reply
Proposed: Process/Start -> runc exec -> tracer and original tool
                                        protected evidence -> no supported endpoint found
```

See the [transport findings](#2-execution-and-evidence), [reference pins](#3-reference-pins-and-policy), [dry controls](#4-local-dry-controls), and [gate decision](#5-gates-and-reopen-criteria). No native package or command is cleared. The authorized x86 Freight worker remains the only planned target.

## 2. Execution and evidence

`W` denotes `/home/user/ntu/aries/.worktrees/freight-optimistic-live-skip`, `S` denotes `W/.cache/check-optimistic-census-15s`, and `T` denotes `/tmp/opencode/team.lQMPNH`.

- `S/cmd/aries-agentenv-replay/guest.go:52–73,114–130` builds the original command and its `runc exec` invocation. The direct proposal puts the tracer inside `runc exec`, before the tool. It does not put the tracer around `runc`. The stock path carries the recorded shell, login flag, arguments, and working directory. Compare the original environment and stdin policy without recording environment values.
- `S/cmd/aries-agentenv-replay/guest.go:29–33,138–156` sends this `Process/Start` payload. The caller does not request an extra FD or an evidence stream. The `runc exec` builder does not set up FD preservation.

  ```go
  payload, err := json.Marshal(struct {
      Process processConfig `json:"process"`
      Stdin   bool          `json:"stdin"`
  }{p, false})
  ```

- `guest.go:189–198,228–253` uses Start, stdout/stderr, End, and Keepalive events. Start marks the executor-start timing; it does not identify the nested tool's first exec. The replay marks completion when the stream returns. The original yield and poll depend on that completion (`S/pkg/replay/harbor/process.go:221–251,270–328`).
- The existing outer exporter is not an input channel for this tracer. The frozen driver makes its private tmpfs **outside** the workload mounts (`T/full-stock-shadow-v1/pilot.py:13–16`). Its outer wrapper receives a command already wrapped by `runc` (`S/cmd/aries-agentenv-replay/guest.go:138–143`; `freight_lifecycle.go:31–37`). Do not expose the private tree or use the prior blocked attach handshake.
- `strace -o` can separate syscall text from the reply. It does not establish protected ownership or route all diagnostics away from stderr. A writable path, checksum, nonce, or collector receipt from the same writable source does not prove authorship or completeness. The local replacement and diagnostic controls below show two distinct failures.
- An FD-preservation option alone does not supply a protected FD. No inspected caller creates and delivers a collector-only endpoint and proves that the tool and its descendants cannot inherit or reopen it. No new mount, socket service, privilege change, or observer rendezvous is in scope. This is a blocker for the pinned path, not a claim that all executor versions lack such support.

**Sources:** `S/cmd/aries-agentenv-replay/{guest.go,freight_lifecycle.go}`; `S/pkg/replay/harbor/process.go`; `T/full-stock-shadow-v1/pilot.py`; `T/operator-to-lead-tool-only-native-channel-feasibility.txt:1–9`.

## 3. Reference pins and policy

These pins identify the intended reference, not a runnable F1 package.

| Input | Pin and verification |
| --- | --- |
| ARIES overlay worktree | `2829c5aec241254d61f322033698ed31526988ba`; checked locally, no tracked changes. |
| Assembled `S` replay | Stock `e4b4a5c9362cfdcceb04fc000df314df2b947e0c`, then release-pin, live, and optimistic patches. `S` is not a separate Git checkout. See hashes below. |
| Freight workload OCI digest | `sha256:f9ffe49f11bcc6e77e33fd1bacd0a60027547526d716575c71e52517ac96daf8`; recorded in both stock receipts. The stock launcher also checks the platform digest if the original platform file is present. |
| Event-feed OCI digest | `sha256:f5975c403f3d3edc43e926ac49a63ea8561f9731ea63366180424380ad952782`; from the unchanged companion script. |
| Guest `runc` | Upstream `v1.5.3`, SHA-256 `50dcc0b257d724fe07f3852c2dda52340223f038227c7572644eec870741223e`; matches the prior operator receipt and the prepare-script gate. |
| Tracer reference | Signed `strace` 6.8 archive SHA-256 `ba6950a96824cdf93a584fa04f0a733896d2a6bc5f0ad9ffe505d9b41e970149`; prior static x86-64 binary SHA-256 `713c64cee05d768151cf208221d42d0ec6b79f61485b3131c80684b4a62cfcd1`. Prior outer-guest use does not prove availability inside the workload. The pinned workload and companion layers did not contain the tracer on the prior scan. |
| Source recording | Harbor trial `fa1d8385-d7d0-4701-b73e-024703e6b34a`; trajectory SHA-256 `9608586b29c936f380fcf5fe0c794e9c3d50065b81ef3af58ad922414ff16cc5`; rollout SHA-256 `4d7eceddbb8536243ea37d17d60fb4feb0c69039f07cca1c608c97b157b82d84`. |
| Seed | `01a22655-3ec1-79b1-bdff-6e8f54771b9b`; 23-entry frozen `parent-seed.json` SHA-256 `7d725507213d97ff469c3c1d8d9a9b7f596ccae98a30ec995ead5011ce177170`. No seed bytes accessed or changed. |
| Frozen kits | Verified all entries of both local `freeze.sha256` files. `full-stock-shadow-v1`: `dc1a59105fe20493bd791bc2a26459822ef757a1a3f87dc7698b9f24734c9ff3`; `optimistic-real-freight-pair-v2`: `2ad29456e7c20f305926078c7cff99684884577a3d5c6489a8577ca34f20386d`. Neither kit is F1. |

Local SHA-256 checks for the inspected inputs:

```text
8ad328b6fc73ca4e523f349ba2447c3322d5c52894261103bb161cb130a2d5e2  W/scripts/snapshot-trace/freight-release-pin.patch
9457e15c886d5c68b8d47bc2eb260fd1146daf55c716178a610bedd94afed070  W/scripts/snapshot-trace/freight-live.patch
6868f1b9a70f3c1e3018dde03f335ade92b24b23cc8f6e81d7bbe1449a4b8c0f  W/scripts/snapshot-trace/freight-optimistic-live.patch
18ae14fb9fc1066cc21815458c953d989edb7a3ea65cd24e8f64687466b2ed13  S/cmd/aries-agentenv-replay/guest.go
03088b231076b241bbc46609ae4b312d1ed7e9cfc86abc1c523950d94b7eb778  S/cmd/aries-agentenv-replay/freight_lifecycle.go
0e8cd82b0513d37433bc70f28788507f6c47caf1d6336d842f820af5ce076db6  S/scripts/zb-trace/stock/prepare-pilot.sh
a4ea3b624b52b55de38e2178becadcae308fec2a175d0b5c63e7be1bc899395c  S/scripts/zb-trace/stock/freight-companion.sh
```

The stock script derives its OCI policy from pinned `runc spec`. It sets a non-terminal process, retains the source image environment plus the event-feed setting, and leaves the root writable. It selects Docker's default capability set for `tb41`, with no `CAP_SYS_PTRACE`. The historical workload receipt reports PID, network, IPC, UTS, mount, and cgroup namespaces. The feed shares the network namespace only; it is not a traced descendant.

The installed worker/provider/guest binary hashes, exact selected base VM image/platform, and current OCI config were not verified locally. The historical guest kernel was `6.18.0-agentenv-nestedvirt`; that is not an exact runtime hash. Actual UID/GID, effective capabilities, seccomp, `NoNewPrivs`, mounts, ptrace policy, and namespace state of this prospective exec remain unverified. Do not use local `runc` or assume that the policy admits tracing.

**Sources:** `T/freight-stock01-receipt.json` and `T/freight-stock02-receipt.json` (`source`); `T/optimistic-real-freight-pair-v2/{contract.txt,freeze.sha256,prepare.py}`; `T/freight-optimistic-pair.zCxOIi/parent-seed.json`; `T/operator-to-lead-freight-inputs-resolved.txt:1`; `T/operator-to-lead-developer-tester-fed1766-local-smoke.txt:1`; `T/operator-to-developer-e2-freight-trace-placement.txt:3–5`; `S/scripts/zb-trace/stock/{prepare-pilot.sh:11–29,81–124,185–189,freight-companion.sh:8–9,24–36}`.

## 4. Local dry controls

Ran on local Linux aarch64, not in `runc` or a VM. `/usr/bin/strace` reported 6.8 and SHA-256 `33b3ea325915f1213dc477d80e0f0b2b09ffeff5e81d98b25a35320fbcbcaf42`. This is not the x86 tracer. For reproduction, use a fresh private directory. Start each command with stdin closed, distinct stdout/stderr pipes, and that directory as cwd. Add `/usr/bin/strace -f -q -o "$trace" --` before the original argv for the direct variant. Add `-DDD` before `-o` for the detached diagnostic variant. Keep a separate trace per case.

| Control | Result |
| --- | --- |
| `/bin/bash -c "printf 'A\000B\n'; printf 'E\000R\n' >&2; /bin/true; exit 23"` | Direct and stock matched both binary streams and exit 23. |
| `/bin/bash -c 'kill -TERM $$'` | Local subprocess status `-15` for stock, direct, and detached. Not an envd signal test. |
| Trace a nonexistent absolute executable path with `-f -q -o` | Launch failed. The tracer diagnostic entered reply stderr. This is not a ptrace-denial test. |
| `/bin/bash -c '(/bin/sleep 1.5; printf x > late) </dev/null >/dev/null 2>&1 & printf O; exit 23'` | All arms returned the same bytes and exit. Stock passed root status and EOF before `late` existed. Direct passed both only after `late` existed. Detached passed root status before `late` existed, but EOF came after. |
| Companion late-write capture, with one byte on each reply stream | Both wrapped captures contained a successful shell exec record, a distinct task's successful write, and that task's exit. This tests fixture observability. It does not independently attest the initial exec. |
| Mode `0600` trace in the tool's own directory | The disposable tool wrote a replacement containing only a fixture marker and renamed it onto the trace path. The inode changed. Exit and reply bytes did not expose the replacement. |

For the late-write case, read root process status before collecting pipe EOF. Check marker presence at both cuts. One local run measured status/EOF at `7/7 ms` stock, `1590/1591 ms` direct, and `17/1523 ms` detached. Timing is separate from the order failure. The detached option is a diagnostic comparison, not the required parent-to-child configuration.

The dry runner used eight-second subprocess deadlines. Both private test trees were removed. The filesystem check found no dry-control directory. No raw trace or private observer data was retained or printed. The local controls do not attest native observer exit, cancel, or cleanup.

**Sources:** Local command results from this F1 session; earlier independent lifetime observation in `T/developer-to-operator-e2-strace-lifetime.txt:1`.

## 5. Gates and reopen criteria

| F1 gate | Decision |
| --- | --- |
| Exact inputs and original policy | Reference pins found. Installed x86 component identity, platform, effective policy, and in-container tracer availability remain unverified. |
| Protected bounded trace and diagnostics | **Blocked.** No supported channel in the inspected executor path. Same-UID trace replacement and reply-stderr diagnostic are reproducible locally. |
| First exec, descendant, and denied start | **Unverified.** An observed text record is not an independent initial-exec witness. A missing executable is not a ptrace denial. |
| Exact reply, status, running/poll, and cancellation | **Blocked for plain wrapping.** Local background-child order changed. Native stream, signal, running/poll, and cancel comparisons were not run. |
| Drain and teardown | Native not run. No completion, failure, or timeout cleanup proof. Do not count an outstanding legitimate child as residue to remove. |

Reopen only if the lead and independent reviewers identify a supported, collector-only channel under the original policy. Before any native request, freeze the complete fixture and exact runtime/image manifest. Require these independent checks:

1. Prove no tool or descendant can alter, replace, truncate, forge, or inherit the writer endpoint. Verify producer identity, bounds, byte counts, digest, completeness, and terminal state. Keep trace and diagnostics separate from both reply streams.
2. Bind a fresh nonce, sequence, VM generation, boot identity, and tracer/root lifetimes. Observe the exact first successful tool exec before it resumes user code. Bind that event to the exported record. Reject a missing initial exec followed by a write and a later exec. Require a descendant write and exit. A denied tracer launch must leave the tool marker absent.
3. Pair stock and wrapped calls through the unchanged executor. Compare exact argv, shell/login mode, cwd, environment, stdin, replies, status, timeout, cancel, first running reply, and later completion/poll. Require the root reply before an independently verified late background write. Do not kill that child to get a pass.
4. Prove drain, observer exit, and residue removal after completion, launch failure, and timeout. Keep existing gates closed if lawful work is still outstanding.

If stock tools cannot supply these checks, propose a separate F1-only scoping, write, and test ticket in an isolated worktree. Do not open I2 as a substitute. A new trust boundary or policy requires a different proposal. No worker access, staging, VM launch, checkpoint, skip, benchmark, source change, or delegation occurred.

**Sources:** `F1-feasibility.md:3–14`; `PLAN.md:3–16`; `I2-implementation.md:3–14`; `W/scripts/snapshot-trace/live_boundary.py:74–130`; `W/scripts/snapshot-trace/classify.py:397–459`; `T/tester-to-lead-freight-tool-v2-2829c5a.txt:5–9`.
