#!/usr/bin/env node
'use strict';

const { execFile, spawn } = require('node:child_process');
const { once } = require('node:events');
const { chmodSync, lstatSync } = require('node:fs');
const { createServer } = require('node:net');
const { dirname, isAbsolute } = require('node:path');
const { setTimeout: delay } = require('node:timers/promises');
const { pathToFileURL } = require('node:url');
const { promisify } = require('node:util');
const {
  run, requireValue, parseJSON, readJSON, MAX_REQUEST_BYTES, MAX_REQUEST_FRAME_BYTES,
  REQUEST_DELIMITER, CONTROL_TIMEOUT_MS,
} = require('./runner.cjs');

const VERSION = '0.157.1';
const EXECUTOR_VERSION = '0.0.0';
const MAX_VERSION_BYTES = 1_024;
const BASH = '/bin/bash';
const SOCKET_PATH_BYTES = 107;
const MAX_NATIVE_CHUNK_BYTES = 8_192;
const MAX_REORDERED_EVENTS = 128;
const MAX_MANAGED_PROCESSES = 64;
const NON_OWNER_PERMISSIONS = 0o077;
const PRIVATE_SOCKET_MODE = 0o700;
const LF = 0x0a;
const COMMAND_ENV_KEYS = ['HOME', 'LANG', 'LC_ALL', 'LOGNAME', 'PATH', 'SHELL', 'TERM', 'TMPDIR', 'USER'];
const execFileAsync = promisify(execFile);

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

async function verifyLauncherVersion(launcher, options, signal) {
  signal.throwIfAborted();
  const probe = execFileAsync(launcher, ['--version'], {
    ...options, timeout: CONTROL_TIMEOUT_MS, maxBuffer: MAX_VERSION_BYTES, killSignal: 'SIGKILL',
  });
  const stop = () => probe.child.kill('SIGKILL');
  signal.addEventListener('abort', stop, { once: true });
  try {
    const { stdout } = await probe.catch(() => {
      signal.throwIfAborted();
      throw new Error('native launcher version check failed');
    });
    requireValue(stdout === `codex-cli ${VERSION}\n`, 'unexpected native launcher release');
  } finally {
    signal.removeEventListener('abort', stop);
  }
}

function nativeLauncher(launcher, options, controller) {
  const { signal } = controller;
  const fail = (message) => controller.abort(new Error(message));
  const child = spawn(launcher, ['exec-server', '--listen', 'stdio://'], {
    ...options,
    stdio: ['pipe', 'pipe', 'ignore'],
  });
  const stopped = new Promise((resolve) => child.once('close', (code) => {
    fail('native launcher disconnected');
    resolve(code);
  }));
  child.once('error', () => fail('could not start native launcher'));
  child.stdin.on('error', () => fail('could not write to native launcher'));

  const env = Object.fromEntries(COMMAND_ENV_KEYS.filter((key) => key in process.env)
    .map((key) => [key, process.env[key]]));
  const processes = new Map();
  let nextProcess = 0;
  let nextRequest = 0;
  let pending;

  function send(message) {
    signal.throwIfAborted();
    child.stdin.write(`${JSON.stringify(message)}\n`);
  }

  async function call(method, params, deadline) {
    const wait = AbortSignal.any([signal, deadline]);
    wait.throwIfAborted();
    requireValue(!pending, 'native request already pending');
    const id = ++nextRequest;
    let abort;
    try {
      return await new Promise((resolve, reject) => {
        abort = () => reject(wait.reason);
        wait.addEventListener('abort', abort, { once: true });
        pending = { id, resolve };
        send({ id, method, params });
      });
    } finally {
      pending = undefined;
      wait.removeEventListener('abort', abort);
    }
  }

  function receive(message) {
    if (Object.hasOwn(message, 'id')) {
      requireValue(pending?.id === message.id
        && (Object.hasOwn(message, 'result') !== Object.hasOwn(message, 'error'))
        && (!Object.hasOwn(message, 'error') || typeof message.error?.message === 'string'),
      'invalid native response');
      pending.resolve(message);
      return;
    }
    const { method, params } = message;
    const process = processes.get(params?.processId);
    requireValue(process && Number.isSafeInteger(params.seq) && params.seq >= process.seq
      && params.seq - process.seq < MAX_REORDERED_EVENTS && !process.events.has(params.seq),
    'invalid native event sequence');
    const event = { method, exitCode: params.exitCode };
    switch (method) {
      case 'process/output':
        requireValue((params.stream === 'stdout' || params.stream === 'stderr')
          && typeof params.chunk === 'string', 'invalid native output');
        event.bytes = Buffer.from(params.chunk, 'base64');
        requireValue(event.bytes.length <= MAX_NATIVE_CHUNK_BYTES
          && event.bytes.toString('base64') === params.chunk, 'invalid native output chunk');
        if (!process.capture) event.bytes = null;
        break;
      case 'process/exited':
        requireValue(Number.isSafeInteger(params.exitCode) && params.sandboxDenied === false,
          'invalid native exit');
        break;
      case 'process/closed':
        break;
      default:
        throw new Error('unexpected native method');
    }
    process.events.set(params.seq, event);
    while (process.events.has(process.seq)) {
      const next = process.events.get(process.seq);
      process.events.delete(process.seq++);
      if (next.method === 'process/output') {
        if (next.bytes) process.capture?.(next.bytes);
      } else if (next.method === 'process/exited') {
        requireValue(process.exitCode === undefined, 'duplicate native exit');
        process.exitCode = next.exitCode;
        process.onExit();
      } else {
        requireValue(process.exitCode !== undefined && process.events.size === 0, 'invalid native close');
        process.onClose();
        processes.delete(process.id);
      }
    }
  }

  async function readFrames() {
    let parts = [];
    let size = 0;
    for await (const chunk of child.stdout) {
      if (signal.aborted) continue;
      for (let start = 0; start < chunk.length;) {
        const end = chunk.indexOf(LF, start);
        const part = chunk.subarray(start, end < 0 ? chunk.length : end);
        size += part.length;
        requireValue(size <= MAX_REQUEST_BYTES, 'native message exceeds byte limit');
        parts.push(part);
        if (end < 0) break;
        receive(parseJSON(Buffer.concat(parts, size)));
        parts = [];
        size = 0;
        start = end + 1;
      }
    }
    fail('native launcher disconnected');
  }
  readFrames().catch(() => fail('invalid native stream'));

  return {
    signal,
    async initialize() {
      const deadline = AbortSignal.timeout(CONTROL_TIMEOUT_MS);
      const { result } = await call('initialize', { clientName: 'aries-harbor-replay' }, deadline);
      requireValue(typeof result?.sessionId === 'string' && result.sessionId
        && result.environmentInfo?.executorVersion === EXECUTOR_VERSION, 'invalid native initialize reply');
      send({ method: 'initialized', params: {} });
      const ready = await call('environment/info', undefined, deadline);
      requireValue(ready.result?.executorVersion === EXECUTOR_VERSION, 'native launcher not initialized');
    },
    async start(cmd, workdir, login, capture) {
      requireValue(processes.size < MAX_MANAGED_PROCESSES, 'native process limit exceeded');
      const id = `process-${++nextProcess}`;
      const exited = deferred();
      const closed = deferred();
      const process = {
        id, capture, seq: 1, events: new Map(), exited: exited.promise, closed: closed.promise,
        onExit: exited.resolve, onClose: closed.resolve,
      };
      processes.set(id, process);
      try {
        // Resolve the start before cancelling this command on client loss.
        const reply = await call('process/start', {
          processId: id, argv: [BASH, ...(login ? ['-l', '-c'] : ['-c']), cmd],
          cwd: pathToFileURL(workdir).href, env, tty: false, pipeStdin: false, arg0: null,
        }, AbortSignal.timeout(CONTROL_TIMEOUT_MS));
        if (reply.error) {
          processes.delete(id);
          throw new Error('could not start command');
        }
        requireValue(reply.result?.processId === id, 'invalid native start reply');
        return process;
      } catch (error) {
        if (processes.has(id)) fail('native command start unconfirmed');
        throw error;
      }
    },
    async terminate(process) {
      if (signal.aborted || !processes.has(process.id)) return;
      try {
        const reply = await call('process/terminate', { processId: process.id },
          AbortSignal.timeout(CONTROL_TIMEOUT_MS));
        requireValue(typeof reply.result?.running === 'boolean', 'invalid native termination reply');
      } catch {
        fail('native command termination unconfirmed');
      }
    },
    async shutdown() {
      child.stdin.end();
      const code = await Promise.race([stopped, delay(CONTROL_TIMEOUT_MS, undefined, { ref: false })]);
      if (code === undefined) {
        child.kill('SIGKILL');
        child.stdin.destroy();
        child.stdout.destroy();
        child.unref();
      }
      return code === 0;
    },
  };
}

async function main() {
  const [path, launcher, ...extra] = process.argv.slice(2);
  requireValue(path && launcher && isAbsolute(path) && isAbsolute(launcher) && !extra.length
    && Buffer.byteLength(path) <= SOCKET_PATH_BYTES, 'expected absolute socket and native launcher paths');
  const directory = dirname(path);
  const stat = lstatSync(directory);
  requireValue(stat.isDirectory() && stat.uid === process.getuid() && !(stat.mode & NON_OWNER_PERMISSIONS),
    'socket directory is not private');
  const controller = new AbortController();
  const { signal } = controller;
  process.stdout.on('error', () => controller.abort(new Error('could not report supervisor readiness')));
  const launcherOptions = {
    cwd: directory,
    env: { HOME: directory, CODEX_HOME: directory, PATH: '/usr/bin:/bin' },
  };
  let native;
  let client;
  const server = createServer({ allowHalfOpen: true }, async (socket) => {
    if (signal.aborted || client) {
      socket.destroy();
      return;
    }
    client = socket;
    const cancellation = new AbortController();
    let responding = false;
    const disconnect = () => {
      if (!responding) cancellation.abort(new Error('wrapper client disconnected'));
    };
    socket.on('error', disconnect);
    socket.once('end', disconnect);
    const closed = new Promise((resolve) => socket.once('close', () => {
      disconnect();
      resolve();
    }));
    socket.setTimeout(CONTROL_TIMEOUT_MS, () => socket.destroy());
    let reply;
    try {
      const request = await readJSON(socket, MAX_REQUEST_FRAME_BYTES, REQUEST_DELIMITER);
      socket.setTimeout(0);
      socket.on('data', () => socket.destroy());
      reply = await run(request, native, cancellation.signal);
    } catch (error) {
      reply = { error: error.message };
    }
    if (cancellation.signal.aborted) socket.destroy();
    else {
      responding = true;
      socket.setTimeout(CONTROL_TIMEOUT_MS);
      socket.end(`${JSON.stringify(reply)}\n`);
    }
    await closed;
    client = undefined;
  });
  const stopReason = new Error('supervisor stopping');
  const stop = () => controller.abort(stopReason);
  process.on('SIGTERM', stop);
  process.on('SIGINT', stop);
  process.stdin.once('end', stop);
  process.stdin.on('error', () => controller.abort(new Error('could not read supervisor owner stream')));
  process.stdin.resume();
  server.on('error', () => controller.abort(new Error('could not bind supervisor socket')));
  try {
    await verifyLauncherVersion(launcher, launcherOptions, signal);
    signal.throwIfAborted();
    native = nativeLauncher(launcher, launcherOptions, controller);
    await native.initialize();
    signal.throwIfAborted();
    const listening = once(server, 'listening', { signal });
    server.listen(path);
    await listening;
    chmodSync(path, PRIVATE_SOCKET_MODE);
    signal.throwIfAborted();
    const stopped = once(signal, 'abort');
    process.stdout.write('{"ready":true}\n');
    await stopped;
    signal.throwIfAborted();
  } catch (error) {
    if (error !== stopReason && error?.cause !== stopReason) throw error;
  } finally {
    process.stdin.destroy();
    server.close();
    client?.destroy();
    if (native && !await native.shutdown()) {
      process.exitCode = 1;
      process.stderr.write('native launcher shutdown unconfirmed\n');
    }
  }
}

main().catch((error) => {
  process.exitCode = 1;
  process.stderr.write(`${error.message}\n`);
});
