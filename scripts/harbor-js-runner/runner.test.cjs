const assert = require('node:assert/strict');
const { spawn, spawnSync } = require('node:child_process');
const { once } = require('node:events');
const { existsSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } = require('node:fs');
const { constants: { signals }, tmpdir } = require('node:os');
const { dirname, join } = require('node:path');
const { test } = require('node:test');
const { setTimeout: delay } = require('node:timers/promises');
const { pathToFileURL } = require('node:url');

const RUNNER = join(__dirname, 'runner.cjs');
const SUPERVISOR = join(__dirname, 'supervisor.cjs');
const MOCK = join(__dirname, 'mock-codex.cjs');
const TIMEOUT_MS = 8_000;
const TEST_TIMEOUT_MS = TIMEOUT_MS * 2;
const CAPTURE_BYTES = 4_096;
const COMMAND_EXIT = 7;
const COMMAND_NOT_FOUND = 127;
const SIGNAL_EXIT_BASE = 128;
const INITIAL_YIELD_MS = 250;
const SLEEP_SECONDS = 1;
const SECONDS_TO_MS = 1_000;
const POLL_MS = INITIAL_YIELD_MS / 10;
const PERMISSION_MASK = 0o777;
const PRIVATE_SOCKET_MODE = 0o700;
const COMMAND_UMASK = 0o027;
const REGULAR_FILE_MODE = 0o666;
const MAX_REQUEST_BYTES = 1024 ** 2;
const CANCEL_TIMEOUT_MS = INITIAL_YIELD_MS * 8;
const INITIAL_TOKEN_LIMIT = 2;
const EMPTY_TOKEN_BUDGET = 0;
const WALL_LIMIT_MS = 750;
const LONG_SLEEP_SECONDS = TIMEOUT_MS / SECONDS_TO_MS;
const FIRST_PART = 'first';
const SECOND_PART = 'last';
const WAIT = 'if (r.session_id) text((await tools.write_stdin({session_id:r.session_id,chars:""})).output);\n';
const STRUCTURED_PRINT = 'text(JSON.stringify(r));';
const TERMINAL_LOSSY_TOKEN_COUNT = 4;
const TERMINAL_PLAIN_TOKEN_COUNT = 2;
const TTY_FALSE = ',"tty":false';

let socketPath;
let stopTrial;
let launcherPID;
test.beforeEach(async (t) => {
  const directory = mkdtempSync(join(tmpdir(), 'aries-wrapper-'));
  socketPath = join(directory, 'trial.sock');
  writeFileSync(join(directory, 'mock-mode'), 'record-pid');
  const savedUmask = process.umask(COMMAND_UMASK);
  let child;
  try {
    child = spawn(process.execPath, [SUPERVISOR, socketPath, MOCK], {
      env: { ...process.env, OPENAI_API_KEY: 'synthetic-only' },
      stdio: ['pipe', 'pipe', 'pipe'],
    });
  } finally {
    process.umask(savedUmask);
  }
  const closed = once(child, 'close');
  let diagnostic = '';
  child.stderr.setEncoding('utf8').on('data', (chunk) => { diagnostic += chunk; });
  stopTrial = (method) => {
    if (method === 'EOF') child.stdin.end();
    else child.kill('SIGTERM');
    return Promise.race([closed, delay(TEST_TIMEOUT_MS, null, { ref: false })]);
  };
  t.after(async () => {
    try {
      const result = await stopTrial();
      if (!result) {
        child.kill('SIGKILL');
        await closed;
        assert.fail('supervisor did not stop');
      }
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });
  const ready = await Promise.race([
    once(child.stdout, 'data').then(([data]) => data.toString()),
    closed.then(() => assert.fail(diagnostic || 'supervisor exited before readiness')),
    delay(TEST_TIMEOUT_MS, undefined, { ref: false }).then(() => assert.fail('supervisor did not become ready')),
  ]);
  assert.deepEqual(JSON.parse(ready), { ready: true });
  assert.equal(statSync(socketPath).mode & PERMISSION_MASK, PRIVATE_SOCKET_MODE);
  launcherPID = Number(readFileSync(join(directory, 'mock-server-pid'), 'utf8'));
  assert.ok(launcherPID > 0);
});

function requestJSON(script, overrides = {}) {
  return JSON.stringify({
    script,
    node_version: process.version,
    login: false,
    workdir: __dirname,
    timeout_ms: TIMEOUT_MS,
    max_output_bytes: CAPTURE_BYTES,
    ...overrides,
  });
}

function run(script, overrides = {}) {
  const result = spawnSync(process.execPath, [RUNNER, socketPath], {
    input: requestJSON(script, overrides),
    encoding: 'utf8',
    timeout: TEST_TIMEOUT_MS,
  });
  assert.ifError(result.error);
  assert.equal(result.signal, null);
  assert.ok(result.stdout, result.stderr);
  assert.equal(result.stderr, '');
  return { status: result.status, result: JSON.parse(result.stdout) };
}

function wrapper(cmd, options = {}) {
  return `const r = await tools.exec_command(${JSON.stringify({ cmd, workdir: __dirname, ...options })});\n`
    + 'text(r.output);\n';
}

function terminalWrapper(cmd, { workdir = __dirname, quoted = false, ttyFalse = false } = {}) {
  const key = (name) => quoted ? JSON.stringify(name) : name;
  return `const r = await tools.exec_command({cmd:${JSON.stringify(cmd)},`
    + `${key('workdir')}:${JSON.stringify(workdir)},${key('yield_time_ms')}:${INITIAL_YIELD_MS},`
    + `${key('max_output_tokens')}:${INITIAL_TOKEN_LIMIT}${ttyFalse ? TTY_FALSE : ''}});`
    + (quoted && !ttyFalse ? ` ${STRUCTURED_PRINT}` : `\n${STRUCTURED_PRINT}\n`);
}

test('terminal tty false uses the same single non-PTY launch as omission', () => {
  const cmd = `printf working; exit ${COMMAND_EXIT}`;
  const explicit = terminalWrapper(cmd, { quoted: true, ttyFalse: true });
  const omitted = explicit.replace(TTY_FALSE, '');
  const expectedStart = {
    cwd: pathToFileURL(__dirname).href, argv: ['/bin/bash', '-c', cmd],
    tty: false, pipeStdin: false, arg0: null,
  };
  const starts = [];
  for (const script of [omitted, explicit]) {
    const { status, result } = run(script);
    assert.equal(status, 0, JSON.stringify(result));
    assert.equal(result.exit_code, COMMAND_EXIT);
    const [serialized, ...other] = result.output;
    assert.deepEqual(other, []);
    const { chunk_id, wall_time_seconds, ...rest } = JSON.parse(serialized);
    assert.match(chunk_id, /^[0-9a-f]{6}$/);
    assert.ok(Number.isFinite(wall_time_seconds) && wall_time_seconds >= 0);
    assert.deepEqual(rest, {
      exit_code: COMMAND_EXIT, original_token_count: TERMINAL_PLAIN_TOKEN_COUNT, output: 'working',
    });
    starts.push(expectedStart);
    const actual = readFileSync(join(dirname(socketPath), 'mock-starts'), 'utf8').trimEnd().split('\n');
    assert.deepEqual(actual.map((entry) => JSON.parse(entry)), starts);
  }
});

test('prints only fresh terminal fields and preserves decoded NUL and nonzero exit', () => {
  const fixtures = [
    [terminalWrapper('printf working'), 0, TERMINAL_PLAIN_TOKEN_COUNT, 'working'],
    [
      terminalWrapper(`printf 'a\\000\\377middlebc'; exit ${COMMAND_EXIT}`, { quoted: true }),
      COMMAND_EXIT,
      TERMINAL_LOSSY_TOKEN_COUNT,
      'Warning: truncated output (original token count: 4)\nTotal output lines: 1\n\n'
        + 'a\0…2 tokens truncated…lebc',
    ],
    [terminalWrapper('printf working', { quoted: true }), 0, TERMINAL_PLAIN_TOKEN_COUNT, 'working'],
  ];
  const ids = new Set();
  for (const [script, exit, tokens, expected] of fixtures) {
    const { status, result } = run(script);
    assert.equal(status, 0, JSON.stringify(result));
    assert.equal(result.exit_code, exit);
    assert.equal(result.output.length, 1);
    const [serialized] = result.output;
    assert.equal(serialized.includes('\0'), false);
    const { chunk_id, wall_time_seconds, ...rest } = JSON.parse(serialized);
    assert.match(chunk_id, /^[0-9a-f]{6}$/);
    ids.add(chunk_id);
    assert.ok(Number.isFinite(wall_time_seconds) && wall_time_seconds > 0);
    assert.deepEqual(rest, { exit_code: exit, original_token_count: tokens, output: expected });
  }
  assert.ok(ids.size > 1);
});

test('runs the converted final shell once and returns its fresh exit', (t) => {
  const workdir = mkdtempSync(join(tmpdir(), 'aries-final-shell-'));
  t.after(() => rmSync(workdir, { recursive: true, force: true }));
  const cmd = `printf x >> effect\nprintf working; exit ${COMMAND_EXIT}`;
  const projected = terminalWrapper(cmd, { workdir });
  const statement = projected.slice(0, -`${STRUCTURED_PRINT}\n`.length);
  const fixture = `
from pathlib import Path
import json
import subprocess
import sys
from test_convert_harbor import (
    CODEX_AGENT, FINAL_SHELL_PLAN_SOURCE, FINAL_SHELL_STATEMENT,
    atif_final_shell_plan_step, write_atif_trial,
)

root = Path(sys.argv[1])
source = root / "source"
script = sys.argv[2] + FINAL_SHELL_PLAN_SOURCE.removeprefix(FINAL_SHELL_STATEMENT)
trial = write_atif_trial(root, [atif_final_shell_plan_step(script)], agent_name=CODEX_AGENT)
subprocess.run([sys.executable, "-B", "convert_harbor.py", "--harbor-trial", str(trial),
                "--output-dir", str(source), "--drop-response-check"], check=True)
print(json.dumps(json.loads((source / trial.name / "bridge" / "tool-calls.jsonl").read_text())["wrapper"]))
`;
  const converted = spawnSync('python3', ['-B', '-c', fixture, workdir, statement], {
    cwd: join(__dirname, '..'), encoding: 'utf8', timeout: TEST_TIMEOUT_MS,
  });
  assert.ifError(converted.error);
  assert.equal(converted.status, 0, converted.stderr);
  const wrapper = JSON.parse(converted.stdout);
  assert.deepEqual(wrapper, { script: projected, workdir, login: false });
  assert.equal(existsSync(join(workdir, 'effect')), false);
  const { status, result } = run(wrapper.script, wrapper);
  assert.equal(status, 0, JSON.stringify(result));
  assert.equal(result.exit_code, COMMAND_EXIT);
  assert.deepEqual(result.output.map((display) => {
    const { exit_code, output } = JSON.parse(display);
    return { exit_code, output };
  }), [{ exit_code: COMMAND_EXIT, output: 'working' }]);
  assert.equal(readFileSync(join(workdir, 'effect'), 'utf8'), 'x');
});

test('rejects a live structured result and reaps only its owned process', async (t) => {
  const survivor = run(wrapper(`printf '%s' "$$"; exec sleep ${LONG_SLEEP_SECONDS}`, {
    yield_time_ms: INITIAL_YIELD_MS,
  }));
  assert.equal(survivor.status, 0, JSON.stringify(survivor.result));
  const survivorPid = Number(survivor.result.output[0]);
  assert.ok(survivorPid > 0);

  const workdir = mkdtempSync(join(tmpdir(), 'aries-terminal-'));
  t.after(() => rmSync(workdir, { recursive: true, force: true }));
  for (const ttyFalse of [false, true]) {
    const marker = ttyFalse ? 'explicit-pid' : 'omitted-pid';
    const cmd = `printf '%s' "$$" > ${marker}; exec sleep ${LONG_SLEEP_SECONDS}`;
    assert.deepEqual(run(terminalWrapper(cmd, { workdir, quoted: true, ttyFalse }), { workdir }),
      failure('structured result requires a native exit'));
    const pid = Number(readFileSync(join(workdir, marker), 'utf8'));
    assert.ok(pid > 0);
    await awaitProcessExit(pid);
    assert.doesNotThrow(() => process.kill(survivorPid, 0));
  }
  assert.deepEqual(run(wrapper('printf next')).result, { output: ['next'], exit_code: 0 });
});

test('foreground wrapper waits past its historical yield for one actual exit', (t) => {
  const workdir = mkdtempSync(join(tmpdir(), 'aries-foreground-'));
  t.after(() => rmSync(workdir, { recursive: true, force: true }));
  const cmd = `printf start >> starts; printf a; sleep ${SLEEP_SECONDS}; printf b >&2; exit ${COMMAND_EXIT}`;
  const { status, result } = run(terminalWrapper(cmd, { workdir }), { foreground: true, workdir });
  assert.equal(status, 0, JSON.stringify(result));
  assert.equal(readFileSync(join(workdir, 'starts'), 'utf8'), 'start');
  assert.equal(result.exit_code, COMMAND_EXIT);
  assert.equal(result.output.length, 1);
  const terminal = JSON.parse(result.output[0]);
  assert.equal(terminal.exit_code, COMMAND_EXIT);
  assert.equal(terminal.output, 'ab');
  assert.equal(Object.hasOwn(terminal, 'session_id'), false);
});

test('foreground wrapper accepts an early native exit without a session', () => {
  const { status, result } = run(terminalWrapper('printf early'), { foreground: true });
  assert.equal(status, 0, JSON.stringify(result));
  assert.equal(result.exit_code, 0);
  assert.equal(JSON.parse(result.output[0]).output, 'early');
});

test('plain foreground waits past yield and returns only the display and fresh exit', (t) => {
  const workdir = mkdtempSync(join(tmpdir(), 'aries-foreground-'));
  t.after(() => rmSync(workdir, { recursive: true, force: true }));
  const cmd = `printf start >> starts; printf a; sleep ${SLEEP_SECONDS}; printf b >&2; exit ${COMMAND_EXIT}`;
  const script = wrapper(cmd, { workdir, yield_time_ms: INITIAL_YIELD_MS });
  assert.deepEqual(run(script, { foreground: true, workdir }),
    { status: 0, result: { output: ['ab'], exit_code: COMMAND_EXIT } });
  assert.equal(readFileSync(join(workdir, 'starts'), 'utf8'), 'start');
  assert.deepEqual(run(wrapper(':'), { foreground: true }),
    { status: 0, result: { output: [''], exit_code: 0 } });
  assert.deepEqual(run(script + WAIT, { foreground: true, workdir }),
    failure('unsupported wrapper'));
  assert.deepEqual(run(script, { foreground: true, workdir, covered_observer: 'not a private field' }),
    failure('unsupported foreground request fields'));
  assert.equal(readFileSync(join(workdir, 'starts'), 'utf8'), 'start');
});

test('foreground wrapper does not admit the standalone tty form', (t) => {
  const workdir = mkdtempSync(join(tmpdir(), 'aries-foreground-'));
  t.after(() => rmSync(workdir, { recursive: true, force: true }));
  const marker = 'started';
  const script = terminalWrapper(`touch ${marker}`, { workdir, quoted: true, ttyFalse: true });
  assert.deepEqual(run(script, { foreground: true, workdir }),
    { status: 1, result: { error: 'unsupported command arguments' } });
  assert.equal(existsSync(join(workdir, marker)), false);
});

for (const [mode, source] of [['structured', terminalWrapper], ['plain', wrapper]]) {
  test(`${mode} foreground enforces deadline and raw bound after yield`, () => {
    const options = { yield_time_ms: INITIAL_YIELD_MS };
    const slow = source(`exec sleep ${LONG_SLEEP_SECONDS}`, options);
    assert.deepEqual(run(slow, { foreground: true, timeout_ms: WALL_LIMIT_MS }),
      failure('command deadline exceeded'));
    const overflow = source(`printf a; sleep ${SLEEP_SECONDS}; printf overflow >&2`, options);
    assert.deepEqual(run(overflow, { foreground: true, max_output_bytes: Buffer.byteLength('a') }),
      failure('command capture limit exceeded'));
  });

  test(`${mode} foreground rejects unconfirmed native termination`, async (t) => {
    const workdir = mkdtempSync(join(tmpdir(), 'aries-foreground-'));
    t.after(() => rmSync(workdir, { recursive: true, force: true }));
    const cmd = `printf '%s' "$$" > active-pid; exec sleep ${LONG_SLEEP_SECONDS}\n# invalid terminate reply`;
    const script = source(cmd, { workdir, yield_time_ms: INITIAL_YIELD_MS });
    const result = run(script, { foreground: true, workdir, timeout_ms: WALL_LIMIT_MS });
    assert.equal(result.status, 1, JSON.stringify(result));
    assert.deepEqual(await stopTrial(), [1, null]);
    await awaitProcessExit(Number(readFileSync(join(workdir, 'active-pid'), 'utf8')));
  });

  test(`${mode} foreground rejects native closure without an exit notification`, async () => {
    const result = run(source('printf lost-exit\n# omit native exit'), { foreground: true });
    assert.equal(result.status, 1, JSON.stringify(result));
    assert.deepEqual(await stopTrial(), [1, null]);
  });
}

test('rejects unsupported structured forms before launch', (t) => {
  const workdir = mkdtempSync(join(tmpdir(), 'aries-terminal-'));
  t.after(() => rmSync(workdir, { recursive: true, force: true }));
  const script = terminalWrapper('touch started', { workdir });
  const explicit = terminalWrapper('touch started', { workdir, quoted: true, ttyFalse: true });
  const unsupported = [
    script + WAIT,
    script + script.replace('const r', 'const s'),
    script.replace('JSON.stringify(r)', 'JSON.stringify(r.output)'),
    script.replace('cmd:', '"cmd":'),
    script.replace('workdir:', '"workdir":'),
    script.replace('cmd:', 'login:false,cmd:'),
    script.replace('cmd:', 'tty:false,cmd:'),
    script.replace('cmd:', 'cmd:"true",cmd:'),
    script.replace('"touch started"', '"touch" + " started"'),
    explicit.replace(TTY_FALSE, ',"tty":true'),
    explicit.replace(TTY_FALSE, ',"tty":"false"'),
    explicit.replace(TTY_FALSE, TTY_FALSE + TTY_FALSE),
    explicit.replace(TTY_FALSE, ',"tty":!true'),
    explicit.replace(TTY_FALSE, ',tty:false'),
    explicit.replace(STRUCTURED_PRINT, 'text(r.output);'),
  ];
  for (const invalid of unsupported) {
    assert.equal(run(invalid, { workdir }).status, 1, invalid);
    assert.equal(existsSync(join(workdir, 'started')), false);
  }
});

test('does not treat a NUL in a structured command as output data', () => {
  assert.deepEqual(run(terminalWrapper('printf a\0b')), failure('invalid command or workdir'));
});

test('does not publish a structured result on deadline or capture overflow', () => {
  const slow = terminalWrapper(`exec sleep ${LONG_SLEEP_SECONDS}`);
  assert.deepEqual(run(slow, { timeout_ms: POLL_MS }), failure('command deadline exceeded'));
  assert.deepEqual(run(terminalWrapper('printf overflow'), { max_output_bytes: EMPTY_TOKEN_BUDGET }),
    failure('command capture limit exceeded'));
});

for (const method of ['SIGTERM', 'EOF']) {
  test(`keeps a no-wait command alive until trial shutdown on ${method}`, async (t) => {
    const workdir = mkdtempSync(join(tmpdir(), 'aries command-'));
    t.after(() => rmSync(workdir, { recursive: true, force: true }));
    const marker = join(workdir, 'effect');
    const cmd = `printf 'pid:%s' "$$"; while [ ! -f release ]; do sleep ${POLL_MS / SECONDS_TO_MS}; done
printf persisted > effect; exec sleep ${LONG_SLEEP_SECONDS}`;
    const result = run(wrapper(cmd, { workdir, yield_time_ms: INITIAL_YIELD_MS }), { workdir });
    assert.equal(result.status, 0, JSON.stringify(result.result));
    const pid = Number(/^pid:(\d+)$/.exec(result.result.output[0])?.[1]);
    assert.ok(pid > 0);
    assert.deepEqual(result.result, { output: [`pid:${pid}`], exit_code: null });
    assert.doesNotThrow(() => process.kill(pid, 0));
    assert.equal(existsSync(marker), false);
    writeFileSync(join(workdir, 'release'), '');
    const deadline = Date.now() + TIMEOUT_MS;
    while (!existsSync(marker) && Date.now() < deadline) await delay(POLL_MS);
    assert.equal(readFileSync(marker, 'utf8'), 'persisted');
    assert.deepEqual(run(wrapper('printf next')).result, { output: ['next'], exit_code: 0 });
    assert.doesNotThrow(() => process.kill(pid, 0));
    const stopped = await stopTrial(method);
    assert.ok(stopped, `supervisor did not stop on ${method}`);
    assert.deepEqual(stopped, [0, null]);
    assert.throws(() => process.kill(launcherPID, 0), { code: 'ESRCH' });
    assert.throws(() => process.kill(pid, 0), { code: 'ESRCH' });
    assert.equal(existsSync(socketPath), false);
  });
}

for (const mode of ['running', 'pending start reply', 'foreground', 'plain foreground']) {
  test(`client loss cancels only its active command (${mode})`, async (t) => {
    const survivor = run(wrapper(`printf '%s' "$$"; exec sleep ${LONG_SLEEP_SECONDS}`, {
      yield_time_ms: INITIAL_YIELD_MS,
    }));
    assert.equal(survivor.status, 0, JSON.stringify(survivor.result));
    const survivorPid = Number(survivor.result.output[0]);
    assert.ok(survivorPid > 0);
    const workdir = mkdtempSync(join(tmpdir(), 'aries-client-loss-'));
    t.after(() => rmSync(workdir, { recursive: true, force: true }));
    const marker = join(workdir, 'active-pid');
    const cmd = `printf '%s' "$$" > active-pid; exec sleep ${LONG_SLEEP_SECONDS}`
      + (mode === 'pending start reply' ? '\n# delay start reply' : '');
    const foreground = mode.endsWith('foreground');
    const script = mode === 'foreground' ? terminalWrapper(cmd, { workdir })
      : wrapper(cmd, { workdir, yield_time_ms: foreground ? INITIAL_YIELD_MS : undefined });
    const client = spawn(process.execPath, [RUNNER, socketPath], { stdio: ['pipe', 'ignore', 'ignore'] });
    const closed = once(client, 'close');
    t.after(() => client.kill('SIGKILL'));
    client.stdin.end(requestJSON(script, foreground ? { workdir, foreground } : { workdir }));
    const deadline = Date.now() + CANCEL_TIMEOUT_MS;
    while (!(existsSync(marker) && statSync(marker).size) && Date.now() < deadline) await delay(POLL_MS);
    const pid = Number(readFileSync(marker, 'utf8'));
    assert.ok(pid > 0);
    if (foreground) await delay(INITIAL_YIELD_MS + POLL_MS);
    assert.ok(client.kill('SIGKILL'));
    assert.deepEqual(await closed, [null, 'SIGKILL']);
    await awaitProcessExit(pid, CANCEL_TIMEOUT_MS);
    assert.doesNotThrow(() => process.kill(survivorPid, 0));
    assert.deepEqual(run(wrapper('printf next')).result, { output: ['next'], exit_code: 0 });
  });
}

test('keeps the task umask for command-created files with a private socket', (t) => {
  const workdir = mkdtempSync(join(tmpdir(), 'aries-umask-'));
  t.after(() => rmSync(workdir, { recursive: true, force: true }));
  const execution = run(wrapper('printf created > mode-file', { workdir }), { workdir });
  assert.equal(execution.status, 0, JSON.stringify(execution.result));
  assert.equal(statSync(join(workdir, 'mode-file')).mode & PERMISSION_MASK,
    REGULAR_FILE_MODE & ~COMMAND_UMASK);
});

test('accepts the maximum UTF-8 payload plus its delimiter, but no extra payload byte', () => {
  const script = wrapper('printf bounded');
  const padding = MAX_REQUEST_BYTES - Buffer.byteLength(requestJSON(script));
  const maximum = script + ' '.repeat(padding);
  assert.equal(Buffer.byteLength(requestJSON(maximum)), MAX_REQUEST_BYTES);
  assert.deepEqual(run(maximum), { status: 0, result: { output: ['bounded'], exit_code: 0 } });
  assert.deepEqual(run(`${maximum} `), failure('message exceeds byte limit'));
});

test('uses native sequence order for events received before the start reply', () => {
  assert.deepEqual(run(wrapper('printf ordered')), {
    status: 0,
    result: { output: ['earlylate'], exit_code: 0 },
  });
});

test('returns ordered output and a nonzero command exit as a script result', () => {
  const cmd = `  printf '%s\\n' "\${PWD##*/}"\nprintf 'é'; printf '  \\n'; exit ${COMMAND_EXIT}\n`;
  assert.deepEqual(run(wrapper(cmd) + WAIT), {
    status: 0,
    result: { output: ['harbor-js-runner\né  \n'], exit_code: COMMAND_EXIT },
  });
});

test('returns the rest of the output from the same shell on an empty wait', () => {
  const cmd = `printf 'first:%s\\n' "$$"; sleep ${SLEEP_SECONDS}; printf 'last:%s\\n' "$$" >&2`;
  const actual = run(wrapper(cmd, { yield_time_ms: INITIAL_YIELD_MS }) + WAIT);
  assert.equal(actual.status, 0, JSON.stringify(actual.result));
  assert.equal(actual.result.exit_code, 0);
  const [initial] = actual.result.output;
  const pid = /^first:(\d+)\n$/.exec(initial)?.[1];
  assert.ok(pid, initial);
  assert.deepEqual(actual.result.output, [initial, `last:${pid}\n`]);
});

test('applies the Codex nested token limit to each result without replaying omitted bytes', () => {
  const cmd = `printf 'a😀\\nbbbé'; sleep ${SLEEP_SECONDS}; printf 'leftover😀'`;
  const wait = WAIT.replace('chars:""', `chars:"","max_output_tokens":${EMPTY_TOKEN_BUDGET}`);
  assert.deepEqual(run(wrapper(cmd, {
    yield_time_ms: INITIAL_YIELD_MS,
    max_output_tokens: INITIAL_TOKEN_LIMIT,
  }) + wait), {
    status: 0,
    result: {
      output: [
        'Warning: truncated output (original token count: 3)\nTotal output lines: 2\n\na…1 tokens truncated…bbé',
        'Warning: truncated output (original token count: 3)\nTotal output lines: 1\n\n…3 tokens truncated…',
      ],
      exit_code: 0,
    },
  });
});

function failure(error) {
  return { status: 1, result: { error } };
}

test('finishes without a session when a background process holds output descriptors', () => {
  const cmd = `sleep ${LONG_SLEEP_SECONDS} & printf 'shell finished'`;
  assert.deepEqual(run(wrapper(cmd, { yield_time_ms: INITIAL_YIELD_MS }) + WAIT, {
    timeout_ms: WALL_LIMIT_MS,
  }), {
    status: 0,
    result: { output: ['shell finished'], exit_code: 0 },
  });
});

test('returns the shell signal as a command exit, not a runner failure', () => {
  assert.deepEqual(run(wrapper('printf before; kill -TERM "$$"')), {
    status: 0,
    result: { output: ['before'], exit_code: SIGNAL_EXIT_BASE + signals.SIGTERM },
  });
});

test('reports a launch failure separately from a command exit of 127', (t) => {
  const directory = mkdtempSync(join(__dirname, '.launch-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const missing = join(directory, 'missing');
  assert.deepEqual(run(wrapper('true', { workdir: missing }), { workdir: missing }),
    failure('could not start command'));
  assert.deepEqual(run(terminalWrapper('true', { workdir: missing }), { workdir: missing }),
    failure('could not start command'));
  assert.deepEqual(run(wrapper(`exit ${COMMAND_NOT_FOUND}`)), {
    status: 0,
    result: { output: [''], exit_code: COMMAND_NOT_FOUND },
  });
});

test('stops and reaps the shell on the wall deadline', (t) => {
  const directory = mkdtempSync(join(__dirname, '.deadline-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const marker = join(directory, 'pid');
  const cmd = `printf '%s' "$$" > ${JSON.stringify(marker)}; exec sleep ${LONG_SLEEP_SECONDS}`;
  assert.deepEqual(run(wrapper(cmd), { timeout_ms: WALL_LIMIT_MS }), failure('command deadline exceeded'));
  const pid = Number(readFileSync(marker, 'utf8'));
  assert.ok(pid > 0);
  const remaining = awaitProcessExit(pid);
  return remaining;
});

async function awaitProcessExit(pid, timeout = WALL_LIMIT_MS) {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    try {
      process.kill(pid, 0);
    } catch (error) {
      if (error.code === 'ESRCH') return;
      throw error;
    }
    await delay(INITIAL_YIELD_MS);
  }
  assert.fail('command process still exists');
}

test('fails on aggregate capture overflow even when the initial result was token-truncated', () => {
  const cmd = `printf '${FIRST_PART}'; sleep ${SLEEP_SECONDS}; printf '${SECOND_PART}'`;
  const script = wrapper(cmd, {
    yield_time_ms: INITIAL_YIELD_MS,
    max_output_tokens: EMPTY_TOKEN_BUDGET,
  }) + WAIT;
  assert.deepEqual(run(script, { max_output_bytes: FIRST_PART.length }),
    failure('command capture limit exceeded'));
});

test('rejects unsupported waits before the command runs', (t) => {
  const directory = mkdtempSync(join(__dirname, '.wait-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const marker = join(directory, 'started');
  const script = wrapper(`touch ${JSON.stringify(marker)}`) + WAIT.replace('chars:""', 'chars:"input"');
  assert.deepEqual(run(script), failure('unsupported wait'));
  assert.equal(existsSync(marker), false);
});

test('requires the resolved login and workdir to match explicit wrapper values', () => {
  assert.deepEqual(run(wrapper('true', { login: true })), failure('resolved login differs from wrapper'));
  assert.deepEqual(run(wrapper('true', { workdir: '/' })), failure('resolved workdir differs from wrapper'));
  assert.deepEqual(run(wrapper('shopt -q login_shell && printf login'), { login: true }), {
    status: 0,
    result: { output: ['login'], exit_code: 0 },
  });
});

test('rejects a command that cannot be passed unchanged as UTF-8', () => {
  assert.deepEqual(run(wrapper("printf '\ud800'")), failure('invalid command or workdir'));
});

test('rejects a mismatched runtime pin', () => {
  assert.deepEqual(run(wrapper('true'), { node_version: '' }), failure('Node.js version does not match request'));
});
