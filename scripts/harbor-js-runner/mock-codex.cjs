#!/usr/bin/env node
'use strict';

const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { appendFileSync, existsSync, readFileSync, writeFileSync } = require('node:fs');
const { constants: { signals } } = require('node:os');
const { createInterface } = require('node:readline');
const { fileURLToPath } = require('node:url');
const { CONTROL_TIMEOUT_MS } = require('./runner.cjs');

const SIGNAL_EXIT_BASE = 128;
const CLI_VERSION = 'codex-cli 0.157.1';
const EXECUTOR_VERSION = '0.0.0';
const ORDER_FIXTURE = 'printf ordered';
const START_REPLY_DELAY_MS = 500;
const VERSION_STALL_MS = 6_000;
const SHUTDOWN_STALL_MS = CONTROL_TIMEOUT_MS * 3;
const mode = existsSync('mock-mode') ? readFileSync('mock-mode', 'utf8') : '';
const info = {
  shell: { name: 'bash', path: '/bin/bash' }, executorVersion: EXECUTOR_VERSION, cwd: 'file:///',
};
const children = new Map();
const failTerminate = new Set();
let initialized = false;

assert.equal(process.env.OPENAI_API_KEY, undefined);
const args = process.argv.slice(2);
if (args.length === 1 && args[0] === '--version') {
  if (mode === 'silent-version') {
    writeFileSync('mock-version-pid', String(process.pid));
    setTimeout(() => {}, VERSION_STALL_MS);
  } else {
    process.stdout.write(`${mode === 'wrong-executable' ? `codex-cli ${EXECUTOR_VERSION}` : CLI_VERSION}\n`);
  }
  return;
}
assert.deepEqual(args, ['exec-server', '--listen', 'stdio://']);
if (mode) writeFileSync('mock-server-pid', String(process.pid));
const send = (value) => process.stdout.write(`${JSON.stringify(value)}\n`);

function launch(id, params) {
  const { processId, cwd, argv, env, tty, pipeStdin, arg0 } = params;
  assert.equal(children.has(processId), false);
  assert.equal(argv[0], '/bin/bash');
  assert.equal(tty, false);
  assert.equal(pipeStdin, false);
  assert.equal(arg0, null);
  assert.equal(env.OPENAI_API_KEY, undefined);
  if (mode === 'record-pid') {
    appendFileSync('mock-starts', `${JSON.stringify({ cwd, argv, tty, pipeStdin, arg0 })}\n`);
  }
  if (argv.at(-1) === ORDER_FIXTURE) {
    const events = [
      ['process/output', { seq: 2, stream: 'stderr', chunk: 'bGF0ZQ==' }],
      ['process/output', { seq: 1, stream: 'stdout', chunk: 'ZWFybHk=' }],
      ['process/exited', { seq: 3, exitCode: 0, sandboxDenied: false }],
      ['process/closed', { seq: 4 }],
    ];
    for (const [method, data] of events) send({ method, params: { processId, ...data } });
    send({ id, result: { processId } });
    return;
  }
  const child = spawn(argv[0], argv.slice(1), {
    cwd: fileURLToPath(cwd), env, detached: true, stdio: ['ignore', 'pipe', 'pipe'],
  });
  let seq = 0;
  const notify = (method, data) => send({ method, params: { processId, seq: ++seq, ...data } });
  child.once('spawn', () => {
    children.set(processId, child);
    if (argv.at(-1).endsWith('\n# invalid terminate reply')) failTerminate.add(processId);
    const reply = () => send({ id, result: { processId } });
    if (argv.at(-1).endsWith('\n# delay start reply')) setTimeout(reply, START_REPLY_DELAY_MS).unref();
    else reply();
  });
  child.once('error', () => send({ id, error: { code: -32603, message: 'mock launch failed' } }));
  for (const stream of ['stdout', 'stderr']) {
    child[stream].on('data', (bytes) => notify('process/output', { stream, chunk: bytes.toString('base64') }));
  }
  child.once('exit', (code, name) => {
    if (!argv.at(-1).endsWith('\n# omit native exit')) {
      notify('process/exited', { exitCode: code ?? SIGNAL_EXIT_BASE + signals[name], sandboxDenied: false });
    }
  });
  child.once('close', () => {
    failTerminate.delete(processId);
    if (children.delete(processId)) notify('process/closed', {});
  });
}

function kill(child) {
  try {
    process.kill(-child.pid, 'SIGKILL');
  } catch (error) {
    if (error.code !== 'ESRCH') throw error;
  }
}

const lines = createInterface({ input: process.stdin, crlfDelay: Infinity });
lines.on('line', (line) => {
  const { id, method, params } = JSON.parse(line);
  if (method === 'initialize') {
    assert.equal(initialized, false);
    if (mode === 'silent-initialize') return;
    const sessionId = mode === 'missing-session' ? undefined : '00000000-0000-4000-8000-000000000001';
    const environmentInfo = mode === 'wrong-initialize' ? { ...info, executorVersion: '0.157.1' } : info;
    send({ id, result: { sessionId, environmentInfo } });
  } else if (method === 'initialized') {
    assert.equal(id, undefined);
    assert.equal(initialized, false);
    initialized = true;
  } else {
    assert.equal(initialized, true);
    switch (method) {
      case 'environment/info':
        send({ id, result: mode === 'wrong-environment' ? { ...info, executorVersion: '0.157.1' } : info });
        break;
      case 'process/start':
        launch(id, params);
        break;
      case 'process/terminate': {
        if (failTerminate.has(params.processId)) {
          send({ id, result: {} });
          break;
        }
        const child = children.get(params.processId);
        if (child) kill(child);
        send({ id, result: { running: Boolean(child) } });
        break;
      }
      default:
        assert.fail(`unexpected native method: ${method}`);
    }
  }
});
lines.on('close', () => {
  for (const child of children.values()) kill(child);
  if (mode === 'stalled-shutdown') setTimeout(() => {}, SHUTDOWN_STALL_MS);
});
