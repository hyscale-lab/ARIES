# F1A handoff: normal-completion evidence

## 1. Decision

**F1A passes local aarch64 qualification at `3d9e3cbc02aadbb2ffc85a58daf4e47389ce592a`.** The static amd64 artifacts built but did not run. Keep I2 on hold until F1 passes. The [tracer design](#2-evidence-contract), [local results](#3-local-results), [pins](#4-build-and-pins), and [native proposal](#5-native-proposal-not-authorized) follow. This handoff supersedes the earlier stop decision, not the [cancellation evidence](F1A-developer-handoff.md#2-local-control).

```text
Process/Start -> runc exec -> strace -> original tool -> existing reply pipes
                              |
                              +-> syscall text, diagnostics, receipt
```

Lead: review the native gate. Tester: verify pins and repeat the controls. Reviewer: check the initial-exec, root-terminal, output-loss and drain hooks. No role has clearance to stage or launch.

## 2. Evidence contract

`--freight-evidence CALL_DIR NONCE SEQUENCE GENERATION -- /absolute/tool [args]` selects a fixed upstream `-f -q -I 2 -ttt -yy -s 0` profile with bounded file output. The opt-in does not add a tracee shell or change signal forwarding. It refuses existing call directories, closed standard descriptors, or a non-absolute tool path. It creates a fresh call directory under an existing parent. The tracee closes the directory and syscall descriptors before exec; the diagnostics descriptor closes on exec. The pre-exec diagnostic path can still report an `execve` error.

The recorder obtains the root PID and ticks at the original fork. While the child is still in upstream pre-exec `TCB_HIDE_LOG` state, the recorder arms only the first decoded `execve`. The event hook checks that syscall state, the original task and original TID, and the kernel `PTRACE_EVENT_EXEC` stop:

```c
		if (freight.initial_pending && !freight.exec_status &&
		    current_tcp->pid == freight.root &&
		    WSTOPSIG(status) == SIGTRAP &&
		    wd->msg == (unsigned long) freight.root && exiting(current_tcp) &&
		    tcp_sysent(current_tcp)->sen == SEN_execve)
			freight.exec_status = status;
```

The recorder closes that range at the same syscall's successful return. It consumes the initial state even if the event is missing. A later same-path exec cannot produce the initial witness. A different hook binds the original child's normal wait status to its exact terminal line. `ECHILD` with no remaining tracees sets drain. Each output file writes up to 8 MiB; overflow discards evidence without stopping the tool. The fixed receipt stays below 16 KiB.

The local verifier checks call identity, byte ranges, root status, task terminals, drain, and file bounds. It computes hashes of the files it verified. Call identity includes the nonce, sequence, VM generation, and boot ID. The workload can access its evidence path. The verifier is not a full syscall decoder and does not authorize skip. Only the independent executor outcome can establish normal completion. Never supply a later successful exit in place of a timeout, cancellation, signal, or incomplete reply.

**Sources:** Patched `src/strace.c:875–880,1551–1559,1772–1777,3723–3725,3907–3942,4073–4093`; `src/freight_evidence.h:25–62,99–180`; `src/error_prints.c:24–66`; `scripts/snapshot-trace/freight-direct/verify.py:12–92`.

## 3. Local results

Host: Linux `6.8.0-149-generic` aarch64. The stock pinned build failed the new opt-in checks before the change. A clean extraction and patch application ran six tests successfully:

- Exact binary stdin, stdout and stderr, including legitimate `strace:` bytes and NULs. The original `argv[0]`, argument spacing, empty argument, cwd, and environment matched. The fixture observed no extra descriptors.
- Normal exits 0 and 23 matched. The nonzero fixture executed the same path twice on the root task. A different PID wrote and exited after the root terminal. Missing initial evidence, substitution of the later exec, trace truncation, and an invalid terminal were refused.
- Denied executable returned without running the marker. Its `EACCES` diagnostic stayed off both reply streams. This was an exec denial, not a native ptrace denial.
- The live `/proc` tracer PID, direct child PID, parent relation and both start ticks matched the receipt. A signaled tool, an intentional TERM cut on the tracer, and a watchdog timeout did not qualify. The timeout tool finished on its own. Its later valid capture did not replace the timeout outcome.
- A tool continued to a normal reply after syscall output reached 8 MiB. The receipt recorded output loss and the verifier refused it. A synthetic over-limit diagnostic file was refused. The tracer uses the same bounded writer for both outputs.
- Reuse of a call directory failed without overwriting its prior receipt or starting the tool.

The existing snapshot-trace suite ran 33 tests: 32 passed and one skipped. The applied source passed `git diff --no-index --check`; patch context spaces were excluded from the tracked patch's whitespace check. Local test directories were removed. No raw tool bytes or syscall text were retained as evidence for this handoff.

**Sources:** `scripts/snapshot-trace/freight-direct/test_direct.py:34–183`; `fixture.c`; clean-build results and `PYTHONPATH=scripts/snapshot-trace python3 -B -m unittest discover -s scripts/snapshot-trace`.

## 4. Build and pins

Use `/home/user/ntu/aries/.worktrees/freight-f1a-tracer-output`, branch `experiment/freight-f1a-tracer-output`. It is separate from the original source and frozen kit worktrees. The [artifact manifest](F1A-pins.sha256) verifies the upstream archive, commit inputs, and local binaries:

```sh
sha256sum -c /tmp/opencode/freight-direct.eMOTvO/F1A-pins.sha256
KIT=$PWD/scripts/snapshot-trace/freight-direct
python3 -B "$KIT/test_direct.py" .cache/f1a/release-arm64/strace-6.8/src/strace \
  .cache/f1a/release-arm64/fixture
```

Local build commands are in `scripts/snapshot-trace/freight-direct/BUILD.md`. The static amd64 tracer has SHA-256 `b547b8af7365b6f22b2e400275a3a5933551961599d9e7e07a22aac274559f91`. The static amd64 fixture has SHA-256 `13a4b414f40c6e0a5355852fd04e62182fa8f302cc8a764bb25a4b0c7239da86`. Both ELF objects are x86-64 with no interpreter or dynamic section. The reference stock tracer is not an F1A binary.

Rebuild amd64 from the aarch64 host with the eight [pinned Ubuntu packages](F1A-toolchain.sha256) at `/tmp/opencode/freight-tool-build.ZXv87R`. Verify their hashes. Use `dpkg-deb -x` to unpack them into a private build tree, not the host system. The following command uses the existing unpacked tree read-only. Start in the F1A worktree. Use a fresh `OUT`.

```sh
set -eu
export LC_ALL=C
KIT=$PWD/scripts/snapshot-trace/freight-direct
ARCHIVE=/home/user/ntu/aries/.worktrees/session-snapshot-trace/.cache/strace-6.8.tar.xz
TOOLS=/tmp/opencode/freight-tool-build.ZXv87R/tools/usr
OUT=$PWD/.cache/f1a/rebuild-amd64
cc=$TOOLS/bin/x86_64-linux-gnu-gcc-13
export PATH="$TOOLS/bin:$PATH"
export LD_LIBRARY_PATH="$TOOLS/lib/aarch64-linux-gnu"
mkdir "$OUT"
mkdir "$OUT/link"
sed "s@/usr/x86_64-linux-gnu/lib/@$TOOLS/x86_64-linux-gnu/lib/@g" \
  "$TOOLS/x86_64-linux-gnu/lib/libm.a" > "$OUT/link/libm.a"
tar -xJf "$ARCHIVE" -C "$OUT"
cd "$OUT/strace-6.8"
patch --fuzz=0 -p1 < "$KIT/strace-6.8.patch"
CC="$cc" CFLAGS="-O2 -g0" CPPFLAGS="-isystem $TOOLS/x86_64-linux-gnu/include" \
  LDFLAGS="-static -L$OUT/link" ./configure --build=aarch64-linux-gnu \
  --host=x86_64-linux-gnu --disable-mpers --without-libunwind --without-libdw --disable-gcc-Werror
make -C src -j8
"$cc" -static -O2 -g0 -Wall -Wextra -Werror -isystem "$TOOLS/x86_64-linux-gnu/include" \
  "$KIT/fixture.c" -o "$OUT/fixture"
readelf -h -l -d src/strace "$OUT/fixture"
sha256sum src/strace "$OUT/fixture"
```

**Sources:** Verified archive and build artifacts; `readelf`; `BUILD.md`; the source and toolchain manifests above.

## 5. Native proposal, not authorized

Keep the original `Process/Start` transport, cwd, non-TTY setting, environment, stdin policy and container. In the wrapped arm only, insert the tracer **inside** the original `runc exec`. The command shape is:

```text
stock:   runc exec --cwd CWD CONTAINER ORIGINAL_TOOL ORIGINAL_ARGS...
wrapped: runc exec --cwd CWD CONTAINER TRACER --freight-evidence ABSENT_CALL_DIR NONCE SEQ GENERATION -- ORIGINAL_TOOL ORIGINAL_ARGS...
```

Use the pinned fixture's `zero` and `again` arguments for initial native exit status checks. Follow with a paired original `/bin/bash -c` command that writes binary replies, forks a late writer, and execs the same path. The shell in that fixture is the original tool, not a tracee trampoline. Then check denied admission and tool-marker absence. Keep the 900 s request deadline and the 960 s outer watchdog. Never use evidence collection as kill authority.

Native proof remains open: exact installed image and runtime manifests, unchanged policy and ptrace admission, original `Process/Start` bytes and status, running and terminal event order, descendant progress, producer identity, observer exit, and owned cleanup after completion or failure. The local trace may delay replies until descendants exit. Do not change legitimate descendant behavior to obtain a pass.

On any native cancellation or timeout, notify the user and lead immediately with the arm, call or stage, and known outcome. Abort the arm before another dispatch or checkpoint. Retain partial evidence, verify cleanup, and do not retry without review. The previous [cancellation reproduction](F1A-repro-cancellation.py) is unchanged; no signal forwarding fix was made.

**Sources:** Updated [F1A ticket](F1A-tracer-output.md), [plan](PLAN.md):14–16, [F1 requirements](F1-operator-reopen.md#4-reopen-gate), and `BUILD.md`.
