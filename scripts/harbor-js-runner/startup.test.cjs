const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const { test } = require('node:test');
const { CONTROL_TIMEOUT_MS } = require('./runner.cjs');

const SUPERVISOR = join(__dirname, 'supervisor.cjs');
const MOCK = join(__dirname, 'mock-codex.cjs');
const STARTUP_TEST_TIMEOUT_MS = CONTROL_TIMEOUT_MS * 4;
const FAILURE = 1;

function rejectStartup(t, mode) {
  const directory = mkdtempSync(join(tmpdir(), 'aries-startup-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const socket = join(directory, 'trial.sock');
  writeFileSync(join(directory, 'mock-mode'), mode);
  const result = spawnSync(process.execPath, [SUPERVISOR, socket, MOCK], {
    encoding: 'utf8', timeout: STARTUP_TEST_TIMEOUT_MS,
  });
  assert.ifError(result.error);
  assert.equal(result.signal, null);
  assert.equal(result.stdout, '', 'supervisor reported readiness');
  assert.equal(existsSync(socket), false);
  assert.equal(result.status, FAILURE);
  return { directory, diagnostic: result.stderr };
}

function assertReaped(path) {
  const pid = Number(readFileSync(path, 'utf8'));
  assert.ok(pid > 0);
  assert.throws(() => process.kill(pid, 0), { code: 'ESRCH' });
}

test('rejects the executor sentinel as a CLI version before starting the server', (t) => {
  const { directory, diagnostic } = rejectStartup(t, 'wrong-executable');
  assert.equal(existsSync(join(directory, 'mock-server-pid')), false);
  assert.equal(diagnostic, 'unexpected native launcher release\n');
});

test('times out and reaps a silent version probe before starting the server', (t) => {
  const { directory, diagnostic } = rejectStartup(t, 'silent-version');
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
  test(`rejects startup and reaps the server: ${mode}`, (t) => {
    const { directory, diagnostic } = rejectStartup(t, mode);
    assertReaped(join(directory, 'mock-server-pid'));
    assert.equal(diagnostic, `${message}\n`);
  });
}
