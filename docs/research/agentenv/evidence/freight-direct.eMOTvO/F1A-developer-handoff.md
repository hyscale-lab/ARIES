# F1A developer handoff: cancellation blocks the patch

## 1. Decision

**Stop F1A. Keep I2 on hold.** A patch limited to diagnostic routing and receipts cannot preserve the original cancellation outcome. The [local control](#2-local-control) measures different exit status and tool progress. The [pinned runc path](#3-source-path) targets the tracer PID instead of the tool PID in the direct variant. No patch, candidate package, commit, or native command is cleared. See the [build pins and limits](#4-pins-and-unverified-gates).

Lead: keep the gate closed. Tester: repeat the local control. Reviewer: verify the signal target and cleanup path against the cited source.

```text
stock: runc exec -> original tool
direct: runc exec -> strace -> original tool
```

## 2. Local control

Run this on local Linux with the archive-built `strace` from section 4:

```sh
python3 -B /tmp/opencode/freight-direct.eMOTvO/F1A-repro-cancellation.py \
  .cache/f1a/pinned/strace-6.8/src/strace
```

The control sends a signal to the owned process PID after it reads the tool's ready marker. Each arm has closed stdin, separate reply pipes, and a fresh temporary directory. Its watchdog is four seconds after the cut. It uses no runc, envd, VM, worker, or recorded workload. It prints only summary fields. It removes each temporary directory after the process status and reply EOF arrive.

```text
TERM default: stock=42, direct=23, streams_match=False, root_exit_42_in_trace=False, continued=True
TERM -I 2: stock=42, direct=-15, streams_match=True, root_exit_42_in_trace=False, continued=False
TERM -I 1: stock=42, direct=-15, streams_match=False, root_exit_42_in_trace=False, continued=True
KILL -I 2: stock=-9, direct=-9, stock_continued=False, direct_continued=True
```

Stock TERM invokes the tool's handler. The handler writes exact binary markers to both pipes and exits 42. `-I 2` relays TERM to the tool, but the tracer reports signal 15. It does not record the tool's terminal syscall-stream line. Default `-o` ignores TERM. `-I 1` lets TERM kill the tracer without a relay. Direct KILL leaves matching client status and bytes, but the tool continues and writes the progress marker. No arm kills a tool descendant to pass. This is not a result for envd request cancellation.

**Sources:** [`F1A-repro-cancellation.py`](F1A-repro-cancellation.py):12–71; output from the archive-built tracer and `/usr/bin/strace`.

## 3. Source path

Pinned runc v1.5.3 resolves to source commit `46365c62967c76a765a5e347f48f0c7b3b571fe9`. Foreground `runc exec` forwards catchable signals to the configured process PID and reports that PID's terminal status. The underlying call is:

```go
return p.cmd.Process.Signal(sig)
```

The target is the original tool in stock execution and `strace` in the direct variant. Thus the local TERM cut models the signal target behind `runc exec`, not its complete executor path. The local KILL cut targets the configured process directly. It is not a claim that runc forwards `SIGKILL`, or that envd sends either signal.

With `-I 2`, upstream cleanup sends the signal to `strace_child` and detaches. `terminate` then uses the tracer's interruption signal instead of waiting for the tool's terminal outcome:

```c
	if (sig) {
		exit_code = 0x100 | sig;
	}
```

Fixing TERM needs a change to signal handling, terminal reaping, and cleanup, not only an evidence hook. `--kill-on-exit` requests `PTRACE_O_EXITKILL` on the tracees. It does not implement a root-only hard stop that preserves legitimate descendants. Do not add this option. Do not change cancellation or executor behavior under F1A.

**Sources:** pinned runc [`signals.go:70–120`](https://github.com/opencontainers/runc/blob/46365c62967c76a765a5e347f48f0c7b3b571fe9/signals.go#L70-L120), [`exec.go:105–114`](https://github.com/opencontainers/runc/blob/46365c62967c76a765a5e347f48f0c7b3b571fe9/exec.go#L105-L114), and [`libcontainer/process_linux.go:130–141`](https://github.com/opencontainers/runc/blob/46365c62967c76a765a5e347f48f0c7b3b571fe9/libcontainer/process_linux.go#L130-L141); archive `src/strace.c:2985–3005,3053–3119,3216–3277,4184–4218`; [F1 reopen scope](F1-operator-reopen.md#4-reopen-gate).

## 4. Pins and unverified gates

- Isolated worktree: `/home/user/ntu/aries/.worktrees/freight-f1a-tracer-output`, branch `experiment/freight-f1a-tracer-output`, unchanged HEAD `2829c5aec241254d61f322033698ed31526988ba`. No tracked diff or isolated implementation commit.
- Upstream `strace-6.8.tar.xz` SHA-256: `ba6950a96824cdf93a584fa04f0a733896d2a6bc5f0ad9ffe505d9b41e970149`. The on-disk archive matched the F1 pin. The archive and existing worktrees were not changed.
- Local stock build: static aarch64, GCC Ubuntu 13.3.0-6ubuntu2~24.04.1, Linux 6.8.0-149-generic. Binary SHA-256: `7a42083dd09b2662898f261e57fb678ddc5eb8bd93d4aa992bafb72133ea7e14`. Distribution control binary `/usr/bin/strace`: `33b3ea325915f1213dc477d80e0f0b2b09ffeff5e81d98b25a35320fbcbcaf42`; same results.
- Cancellation fixture SHA-256: `514bb529398b5e25a4557a5f9023b53bfaaf4bd94618d0ae559f37f7d0a4b315`.
- No candidate amd64 tracer or fixture pin. A stock amd64 cross-configure with the existing unpacked Ubuntu GCC toolchain failed to find `log10`. Its absolute `libm.a` references point outside the unpacked toolchain. This build issue is separate from the cancellation stop. Do not substitute the prior stock x86 pin.

Build the local stock tracer from the archive in the isolated worktree:

```sh
archive=/home/user/ntu/aries/.worktrees/session-snapshot-trace/.cache/strace-6.8.tar.xz
mkdir -p .cache/f1a/pinned
tar -xJf "$archive" -C .cache/f1a/pinned
(
  cd .cache/f1a/pinned/strace-6.8
  export LC_ALL=C
  LDFLAGS=-static ./configure --disable-mpers --without-libunwind --without-libdw --disable-gcc-Werror
  make -C src -j8
)
```

No exact initial exec binding, terminal receipt, separated diagnostic candidate, or output bounds were qualified. Native ptrace admission, effective policy, installed pins, reply and poll order, request cancellation, progress, and cleanup remain unverified. No worker access, staging, launch, checkpoint, skip, executor change, or push occurred.

**Sources:** [F1A ticket](F1A-tracer-output.md), [pinned input roster](F1-operator-reopen.md#2-pin-and-source-proof), local `sha256sum`, `file`, `git status`, native build, and cross-configure output.
