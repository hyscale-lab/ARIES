# Harbor JavaScript wrapper runner

Run the supervisor and wrapper clients inside the existing Linux task
sandbox, as the task command user. The sandbox supplies isolation. The
private socket does not protect against other processes with the same user.
Do not run recorded wrappers on the host.

## Trial ownership

Start one supervisor per trial:

```text
/path/to/node supervisor.cjs /absolute/private/trial.sock /path/to/codex
```

Provision the trusted Codex `0.157.1` release artifact. Verify its pinned
SHA-256 checksum before you extract the binary. Use a supported Node.js
24 release for production. Use an empty, owner-only directory for the
socket. The Linux socket path must fit in 107 UTF-8 bytes.

The supervisor first runs `codex --version`. The probe must exit
successfully within two seconds and print exactly `codex-cli 0.157.1`
followed by LF on stdout. This check does not replace checksum verification.
Only then does the supervisor start `codex exec-server --listen stdio://`.
Both invocations use the private directory as `HOME`, `CODEX_HOME`, and
workdir. They do not inherit the supervisor's environment. Bash receives
only the supervisor's `HOME`, `LANG`, `LC_ALL`, `LOGNAME`, `PATH`, `SHELL`,
`TERM`, `TMPDIR`, and `USER`, if set. Do not stage credentials in the
directory or start the supervisor with model credentials.

Wait for `{"ready":true}` on supervisor stdout. The supervisor sends this
line after it confirms native initialization and binds the socket. The
two-second initialization limit covers both `initialize` and
`environment/info`. Both replies must report `executorVersion: "0.0.0"`.
This protocol value does not identify the executable release. The trial
owner must also bound the full startup, including receipt of the ready line.
The supervisor sets the socket mode to `0700` without changing the umask
of the launcher or Bash.

Keep supervisor stdin open from launch through all wrappers. Send no data
on this private ownership channel. It is not shell input. At trial
teardown, close this channel and wait for supervisor exit within a
deadline. EOF requests the same shutdown as `SIGTERM`, including during
startup. The supervisor closes the socket and the launcher's stdin. The
launcher has two seconds to exit before the supervisor sends `SIGKILL`
and reports failure.

EOF alone does not confirm termination. Successful supervisor exit
confirms that it joined any launcher it started. It does not confirm
that all task processes stopped. Retain the sandbox removal gate for
normal and partial start cleanup.

## Wrapper client

Run `/path/to/node runner.cjs /absolute/private/trial.sock`. Send one UTF-8
JSON object on stdin and close stdin. Submit one wrapper at a time.

- `script`: The unchanged JavaScript source.
- `node_version`: The exact Node.js version of both processes, including `v`.
- `login`: The required resolved shell login setting. If the wrapper has
  `login`, it must agree. The Harbor converter supplies `false` when the
  wrapper omits `login`. The client does not apply this default.
- `workdir`: The resolved absolute command directory. It must agree with
  the literal wrapper `workdir`.
- `timeout_ms`: A positive wrapper deadline in milliseconds. It does not
  limit the lifetime of a command after successful wrapper return.
- `max_output_bytes`: A raw capture limit from zero to 1 MiB, inclusive.
  The limit applies across all collection calls before nested truncation.
- `foreground`: If present, must be `true`. ARIES sends it for a verified
  plain display or adjacent live producer and empty terminal observer pair.
  A foreground plain display cannot include a local wait. The request
  contains no historical handle, observer source, or observer timing.
  Requests without this field keep their existing behavior.

The supervisor checks the wrapper shape and evaluates the original source.
The text-output form allows one literal command. Without `foreground`,
it can also include a conditional empty wait.
Bash starts without a PTY or writable stdin. The empty wait consumes only
new output from the same command. The initial yield defaults to 10 seconds
and is limited to 250 ms through 30 seconds. The empty wait is limited to
five through 300 seconds and defaults to five seconds. After process exit,
output collection waits at most 50 ms for closure, within the other limits.

The request payload limit is 1 MiB. The client sends one JSON frame with
one additional LF byte on the socket. It keeps its write side open until
the reply. The native message limit is 1 MiB. The supervisor tracks at
most 64 commands and stops retaining their output when the wrapper
returns. It keeps reading native notifications until stream closure.
It does not initiate a wait or send input after wrapper return.

If the client disconnects during the wrapper, the supervisor cancels its
command. It waits for a pending native start reply within the control
limit, then terminates only that command. An unconfirmed native start or
termination fails the supervisor. A disconnect after the supervisor
starts a reply does not cancel a successful no-wait command.

## Result

- Exit `0`: One JSON line with `output`, the ordered strings passed to
  `text`, and `exit_code`, the native command exit status. The status is
  `null` only if a legacy wrapper returns before it observes command exit. The
  launcher keeps that command. The result exposes no native process handle.
- Exit `1`: One JSON line with `error` and no partial output. Treat missing
  or malformed replies as failure. A nonzero command exit is not a
  wrapper failure.

An explicit `max_output_tokens` uses the [Codex nested formatter] on each
collected chunk. Truncated bytes do not return in the next chunk. The
output does not include the outer Codex envelope or establish historical
output equality.

### Foreground execution

With `foreground: true`, the runner starts one native command and waits for
exit instead of returning at the source yield. The existing deadline,
cancellation, and raw capture limits still apply. The runner does not poll
or send input. Timeout, lost exit, capture overflow, or unconfirmed
termination cannot establish success. On failure the wrapper requests
termination of its owned command. It does not confirm descendant absence.

A foreground plain reply has one output string and a non-null fresh native
exit status. An empty output string and a nonzero exit are both valid.
The original text-output form keeps its existing lifetime behavior when
`foreground` is absent.

### Terminal JSON form

The runner also accepts one literal `exec_command` bound to `r`, followed
by `text(JSON.stringify(r));`. The four keys, in order, are `cmd`,
`workdir`, `yield_time_ms`, and `max_output_tokens`. Use either all bare
keys or bare `cmd` with the other three quoted. Only the latter standalone
layout may add a fifth key, `"tty":false`, with the quoted key and literal
boolean `false`. Separate the command and print with one LF or one or
more spaces or tabs. One final LF is optional. Use a matching normalized
absolute workdir without a trailing slash and resolved `login: false`.
No wait, second operation, or other option is allowed.

The runner uses the existing launcher, deadline, and post-exit drain.
It preserves the command bytes. Without `foreground`, the terminal JSON
form fails if the yield ends before native exit.

On success, `output` contains one JSON string with fresh fields:

- `chunk_id`: Three random bytes in lowercase hexadecimal.
- `wall_time_seconds`: Elapsed collection time from a monotonic clock.
- `exit_code`: The observed native integer, including nonzero status.
- `original_token_count`: The UTF-8 byte count of decoded output before
  truncation, divided by four and rounded up.
- `output`: Decoded output text with the existing token limit. JSON escapes NUL
  in this field. Source and command validation still reject NUL.

The object has no `session_id`. The outer `exit_code` repeats the observed
native status. A nonzero shell status is not a wrapper failure.

The [Harbor converter](../../docs/replay-limitations.md#harbor-conversion-limits)
admits this form only with a verified terminal receipt in the same call or
in the covered observer, and with `--drop-response-check`.
Replay also requires `replay.response_check: false`.
The receipt fields are not passed to the runner. Import of this form does
not establish saved-job eligibility or historical output equality.

Run `node --test scripts/harbor-js-runner/*.test.cjs` to test with a
mock of the [pinned protocol]. These tests do not verify native pipe
behavior or the provisioned binaries.

[pinned protocol]: https://github.com/openai/codex/blob/36650394c5b38c2990ccf2a3457165ca3e9d9726/codex-rs/exec-server/README.md
[Codex nested formatter]: https://github.com/openai/codex/blob/44918ea10c0f99151c6710411b4322c2f5c96bea/codex-rs/utils/output-truncation/src/lib.rs#L12-L29
