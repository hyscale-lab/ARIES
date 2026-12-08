# F1 operator handoff: stock tracer still blocked

## 1. Decision

**Do not stage stock `strace` 6.8 for F1. I2 is not ready.** A trusted per-call file and waiting for descendants are now permitted. They do not solve the remaining blocker: the pinned tracer sends kernel exec-stop evidence and launch diagnostics to the tool's stderr. `-o` only routes syscall text. Redirecting FD 2 also redirects the tool's stderr.

```text
Process/Start -> original runc exec -> strace parent -> original tool
                                     syscall text -> per-call file
                                     diagnostics ---+
                                     tool stderr ---+-> one reply stream
```

See the [pin and source proof](#2-pin-and-source-proof), [dry controls](#3-dry-controls), and [reopen gate](#4-reopen-gate). The earlier [handoff](F1-operator-handoff.md) remains unchanged. Its local replacement and delay results are historical evidence, not current failures by themselves.

## 2. Pin and source proof

The only target is the previously authorized disposable native x86 Freight worker. Retain ARIES overlay `2829c5aec241254d61f322033698ed31526988ba`, stock source `e4b4a5c9362cfdcceb04fc000df314df2b947e0c`, and seed `01a22655-3ec1-79b1-bdff-6e8f54771b9b`. See the [original pin roster](F1-operator-handoff.md#3-reference-pins-and-policy) for the assembly and frozen kit hashes.

- Freight workload: `sha256:f9ffe49f11bcc6e77e33fd1bacd0a60027547526d716575c71e52517ac96daf8`. Event feed: `sha256:f5975c403f3d3edc43e926ac49a63ea8561f9731ea63366180424380ad952782`.
- Guest `runc` v1.5.3 SHA-256: `50dcc0b257d724fe07f3852c2dda52340223f038227c7572644eec870741223e`.
- Signed `strace` 6.8 archive SHA-256: `ba6950a96824cdf93a584fa04f0a733896d2a6bc5f0ad9ffe505d9b41e970149`. Previous static x86 tracer SHA-256: `713c64cee05d768151cf208221d42d0ec6b79f61485b3131c80684b4a62cfcd1`. This is a reference, not a deployable F1 tracer.

`Z` denotes `/home/user/ntu/aries/.worktrees/session-snapshot-trace/.cache/strace-6.8/src`. The archive digest matched. The two inspected source files matched the archived bytes.

- Direct mode forks the future tracee without an added launcher exec. On Linux MMU, the child stops before `execve`. A `PTRACE_TRACEME` error exits before the tool. If the parent instead uses `PTRACE_SEIZE` and setup fails, it terminates the stopped pre-exec child. These are source paths, not a native admission result (`Z/strace.c:1542–1586,1598–1601,1743–1796`).
- The tracer requests `PTRACE_O_TRACEEXEC`. `wait4` supplies the stop, and `-d` prints its PID and event before dispatch. The tracer handles the exec stop before restarting the task. This provides a kernel-origin witness separate from the syscall text. A complete F1 receipt must still bind the witness to the original tool's root lifetime and exact syscall record (`Z/strace.c:73–74,3177–3212,3664–3719,3805–3816,4036–4098`).
- `-o` changes `shared_log`, not the diagnostic output. `print_debug_info` calls `error_msg`, which writes to stderr. The tracee closes only the trace-output FD, not tool stderr (`Z/strace.c:1546–1547,1727,3025–3043,3212`; `Z/error_prints.c:25–66`).

  ```c
  error_msg("[wait(0x%06x) = %u] %s%s", status, pid, buf, evbuf);
  ```

- `Process/Start` carries no extra reply channel. It returns stdout/stderr and the original executor status. Removing strings with a `strace:` prefix cannot recover exact stderr. The tool can emit such strings as normal output. Omitting `-d` loses the separate kernel-stop witness and does not silence launch errors.
- Do not use `--syscall-limit` as a byte cap. It detaches tracees, can clear `strace_child`, and suppresses the limit notice in quiet mode. `-o '|…'` only routes syscall text. The source documents a drain shortcut when that logger is live. Neither qualifies completeness or root status (`Z/strace.c:3594–3599,3623–3641`).

**Sources:** `Z/{strace.c,error_prints.c}`; the pinned `strace-6.8.tar.xz`; [prior source and pin roster](F1-operator-handoff.md#3-reference-pins-and-policy); assembled `cmd/aries-agentenv-replay/guest.go:117–156,167–186,228–253`; `F1-feasibility.md:6–10`.

## 3. Dry controls

Ran only on local Linux aarch64 with `/usr/bin/strace` 6.8, SHA-256 `33b3ea325915f1213dc477d80e0f0b2b09ffeff5e81d98b25a35320fbcbcaf42`. Used fresh temporary directories, closed stdin, and separate reply pipes. This is not the x86 artifact or an envd/runc test.

- Started `/bin/bash -c` with a fixture that writes binary stdout and stderr. It forks a child that writes one marker and exits. The root waits, then execs the **same** `/bin/bash` path and exits 23. `strace -f -q -o FILE --` preserved both exact streams and exit 23 on this success case.
- Added `-d`. The root had two distinct kernel `EVENT_EXEC (4)` wait events, two successful same-path syscall records, and terminal status 23. The child had a successful write and a distinct terminal record. The two execs show why a pathname match or a later successful exec is insufficient. Debug bytes contaminated the original stderr. Redirecting FD 2 moved original tool bytes too. The fixture's legitimate stderr included `strace:` and a NUL byte.
- Started an absolute non-executable fixture with `-f -q -o FILE`. Launch failed with `EACCES`, no tool marker appeared, and tracer diagnostics still entered stderr. This is an exec denial, not a native ptrace denial.
- Sent `SIGTERM` to the owned subprocess after its tool wrote a readiness marker. Stock returned signal 15. Default direct `-o` ignored this signal and returned 0. Direct `-I 2` returned signal 15. The source selects `INTR_NEVER` for `-o FILE PROG` unless overridden (`Z/strace.c:3053–3070,3106–3113`). Treat `-I 2` as a candidate for paired testing, not proof of envd client cancellation or descendant cleanup.

Both dry-control directories were removed. No raw trace, tool bytes, credentials, or private observer data were retained or printed. The prior delayed root/descendant comparison remains in the [historical controls](F1-operator-handoff.md#4-local-dry-controls). It is not a gate failure under the revised plan.

**Sources:** Sanitized local command results from this follow-up; `Z/strace.c:3053–3070,3106–3113`; [historical controls](F1-operator-handoff.md#4-local-dry-controls).

## 4. Reopen gate

No stock package satisfies the separate-diagnostics and exact-stderr requirements. Do not stage a shell trampoline that becomes the first traced exec. Do not reconstruct tool stderr from the trace or strip mixed lines. No privilege, seccomp, mount, namespace, or permission changes. No outer attach or rendezvous.

**Propose a separate F1-only write and test ticket before any code.** Use an isolated worktree. Start with the pinned `strace` archive, not the replay runner. Limit the change to diagnostic routing and a bounded exec/terminal receipt. Keep the direct fork and actual tool `execve`. Preserve argv, `argv[0]`, cwd, environment, stdin, stdout, and stderr. Ensure evidence FDs cannot survive into the tool. The trusted-tool assumption permits a tool-writable path; it does not prove tamper resistance. Freeze the new source, x86 binary and fixture hashes for independent tester, reviewer, and lead clearance.

The smallest acceptable fixture must:

1. Bind first fork, root start ticks, tracer lifetime, kernel initial-exec stop, exact syscall record, nonce, sequence, VM generation and boot ID. Reject a missing initial exec followed by a later exec on the same task. Require descendant write/exit and a denied startup with no tool marker.
2. Cap syscall text and diagnostics at **8 MiB each**, plus a **16 KiB receipt**. Mark overflow or loss invalid without reporting a passing run. Record sizes, digests, producer and terminal/drain state. Do not impose a new file-size limit on the tool or use a transport cap as kill authority.
3. Use a **900 s infrastructure deadline per call** and a **960 s outer watchdog**. At the deadline, cancel the stock executor request. At the watchdog, stop the owned host request client only. Neither proves guest cancellation. Use a separate intentional cancel case with a declared cut after the ready marker. Check actual workload progress and eventual guest teardown without killing legitimate children for a pass.
4. Pair stock and wrapped through the original `Process/Start`. Freeze `runc exec` placement and exact tool inputs. Compare reply bytes, exit/signal, running and terminal status, and progress independently. Delay alone may pass. Keep the source schedule and pause guard. Verify observer exit and residue removal after success, refusal, and timeout. Keep trace out of both reply streams.

Native tracer admission, effective policy, exact installed runtime manifests, and teardown remain unverified. No SSH, worker staging, native launch, replay runner changes, checkpoint, skip, or benchmark occurred.

**Sources:** `PLAN.md:3–16`; `F1-feasibility.md:3–14`; `I2-implementation.md:3–14`; `Z/strace.c:1542–1601,1727–1796,3590–3641,3664–3719`.
