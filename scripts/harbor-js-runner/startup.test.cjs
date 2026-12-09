const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const { test } = require('node:test');
const { setTimeout: delay } = require('node:timers/promises');
const { CONTROL_TIMEOUT_MS } = require('./runner.cjs');

const SUPERVISOR = join(__dirname, 'supervisor.cjs');
const MOCK = join(__dirname, 'mock-codex.cjs');
const STARTUP_TEST_TIMEOUT_MS = CONTROL_TIMEOUT_MS * 4;
const PID_POLL_MS = 20;
const FAILURE = 1;

function startSupervisor(t, mode) {
  const directory = mkdtempSync(join(tmpdir(), 'aries-startup-'));
  const socket = join(directory, 'trial.sock');
  writeFileSync(join(directory, 'mock-mode'), mode);
  const child = spawn(process.execPath, [SUPERVISOR, socket, MOCK], {
    timeout: STARTUP_TEST_TIMEOUT_MS, killSignal: 'SIGKILL',
  });
  let stdout = '';
  let stderr = '';
  child.stdout.setEncoding('utf8').on('data', (chunk) => { stdout += chunk; });
  child.stderr.setEncoding('utf8').on('data', (chunk) => { stderr += chunk; });
  const result = once(child, 'close').then(([status, signal]) => ({ status, signal, stdout, stderr }));
  t.after(async () => {
    await result;
    rmSync(directory, { recursive: true, force: true });
  });
  return { child, directory, socket, result };
}

test('owner EOF reports failure if the launcher does not join', async (t) => {
  const { child, socket, result } = startSupervisor(t, 'stalled-shutdown');
  const [data] = await Promise.race([
    once(child.stdout, 'data'),
    result.then(() => assert.fail('supervisor exited before readiness')),
  ]);
  assert.deepEqual(JSON.parse(data), { ready: true });
  child.stdin.end();
  assert.deepEqual(await result, {
    status: FAILURE, signal: null, stdout: '{"ready":true}\n', stderr: 'native launcher shutdown unconfirmed\n',
  });
  assert.equal(existsSync(socket), false);
});

async function rejectStartup(t, mode) {
  const { directory, socket, result } = startSupervisor(t, mode);
  const { status, signal, stdout, stderr } = await result;
  assert.equal(signal, null);
  assert.equal(stdout, '', 'supervisor reported readiness');
  assert.equal(existsSync(socket), false);
  assert.equal(status, FAILURE);
  return { directory, diagnostic: stderr };
}

function assertReaped(path) {
  const pid = Number(readFileSync(path, 'utf8'));
  assert.ok(pid > 0);
  assert.throws(() => process.kill(pid, 0), { code: 'ESRCH' });
}

test('rejects the executor sentinel as a CLI version before starting the server', async (t) => {
  const { directory, diagnostic } = await rejectStartup(t, 'wrong-executable');
  assert.equal(existsSync(join(directory, 'mock-server-pid')), false);
  assert.equal(diagnostic, 'unexpected native launcher release\n');
});

test('times out and reaps a silent version probe before starting the server', async (t) => {
  const { directory, diagnostic } = await rejectStartup(t, 'silent-version');
  assert.equal(existsSync(join(directory, 'mock-server-pid')), false);
  assertReaped(join(directory, 'mock-version-pid'));
  assert.equal(diagnostic, 'native launcher version check failed\n');
});

for (const [mode, message] of [
  ['missing-session', 'invalid native initialize reply'],
  ['wrong-initialize', 'invalid native initialize reply'],
  ['wrong-environment', 'native launcher not initialized'],
  ['silent-initialize', 'The operation was aborted due to timeout'],
]) {
  test(`rejects startup and reaps the server: ${mode}`, async (t) => {
    const { directory, diagnostic } = await rejectStartup(t, mode);
    assertReaped(join(directory, 'mock-server-pid'));
    assert.equal(diagnostic, `${message}\n`);
  });
}

for (const [mode, pidFile] of [
  ['silent-version', 'mock-version-pid'],
  ['silent-initialize', 'mock-server-pid'],
]) {
  test(`owner EOF stops startup without readiness: ${mode}`, async (t) => {
    const { child, directory, socket, result } = startSupervisor(t, mode);
    const path = join(directory, pidFile);
    const deadline = Date.now() + CONTROL_TIMEOUT_MS;
    while (!existsSync(path) && Date.now() < deadline) await delay(PID_POLL_MS);
    assert.ok(existsSync(path), 'native launcher did not start');
    child.stdin.end();
    assert.deepEqual(await result, { status: 0, signal: null, stdout: '', stderr: '' });
    assertReaped(path);
    assert.equal(existsSync(socket), false);
    if (mode === 'silent-version') assert.equal(existsSync(join(directory, 'mock-server-pid')), false);
  });
}
