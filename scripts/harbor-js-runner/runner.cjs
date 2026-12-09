#!/usr/bin/env node
'use strict';

const { randomBytes } = require('node:crypto');
const { once } = require('node:events');
const { createConnection } = require('node:net');
const { isAbsolute, normalize } = require('node:path');
const { performance } = require('node:perf_hooks');
const { setTimeout: delay } = require('node:timers/promises');

const MAX_REQUEST_BYTES = 1024 ** 2;
const REQUEST_DELIMITER = '\n';
const MAX_REQUEST_FRAME_BYTES = MAX_REQUEST_BYTES + Buffer.byteLength(REQUEST_DELIMITER);
const MAX_CAPTURE_BYTES = MAX_REQUEST_BYTES;
const LINUX_PATH_MAX = 4096;
const MAX_TIMER_MS = 2 ** 31 - 1;
const CONTROL_TIMEOUT_MS = 2_000;
const MAX_REPLY_BYTES = MAX_REQUEST_BYTES * 8;
const DEFAULT_EXEC_MS = 10_000;
const MIN_EXEC_MS = 250;
const MAX_EXEC_MS = 30_000;
const MIN_EMPTY_WAIT_MS = 5_000;
const MAX_EMPTY_WAIT_MS = 300_000;
const POST_EXIT_DRAIN_MS = 50;
const SESSION_ID = 1;
const CHUNK_ID_BYTES = 3;
const MS_PER_SECOND = 1_000;
const BYTES_PER_ESTIMATED_TOKEN = 4;
const UTF8_PREFIX_MASK = 0xc0;
const UTF8_CONTINUATION_PREFIX = 0x80;
const AsyncFunction = (async () => {}).constructor;

const JSON_STRING = String.raw`"(?:[^"\\\x00-\x1f]|\\(?:["\\/bfnrt]|u[\da-fA-F]{4}))*"`;
const UNSIGNED = String.raw`(?:0|[1-9]\d*)`;
const EXEC_START = /^\s*const r = await tools\.exec_command\(\{/y;
const EXEC_END = /\s*\}\);(?:\s*text\(r\.output\);\s*|(?:\n|[ \t]+)(text\(JSON\.stringify\(r\)\);)\n?)/y;
const WAIT = new RegExp(String.raw`if \(r\.session_id\)\s*text\(\(await tools\.write_stdin\(\{session_id:r\.session_id,\s*chars:""(?:,\s*(?:yield_time_ms|"yield_time_ms"):(${UNSIGNED}))?(?:,\s*(?:max_output_tokens|"max_output_tokens"):(${UNSIGNED}))?\}\)\)\.output\);\s*$`, 'y');
const PROPERTY = new RegExp(String.raw`\s*(${JSON_STRING}|[a-z_]+)\s*:\s*(${JSON_STRING}|${UNSIGNED}|true|false)\s*`, 'y');
const EXEC_KEYS = new Set(['cmd', 'workdir', 'login', 'yield_time_ms', 'max_output_tokens', 'tty']);
const TERMINAL_KEYS = new Set([
  'cmd,workdir,yield_time_ms,max_output_tokens',
  'cmd,"workdir","yield_time_ms","max_output_tokens"',
  'cmd,"workdir","yield_time_ms","max_output_tokens","tty"',
]);
const FOREGROUND_FIELDS = new Set([
  'script', 'login', 'workdir', 'node_version', 'timeout_ms', 'max_output_bytes', 'foreground',
]);

function requireValue(condition, message) {
  if (!condition) throw new Error(message);
}

function unsigned(value) {
  return Number.isSafeInteger(value) && value >= 0;
}

function shellString(value) {
  return typeof value === 'string' && !/[\0\uD800-\uDFFF]/u.test(value);
}

function matchAt(pattern, script, offset) {
  pattern.lastIndex = offset;
  return pattern.exec(script);
}

function validate({ script, login, workdir, foreground }) {
  const start = matchAt(EXEC_START, script, 0);
  requireValue(start, 'unsupported wrapper');
  const args = Object.create(null);
  const keys = [];
  let offset = start[0].length;
  let end;
  while (!(end = matchAt(EXEC_END, script, offset))) {
    const pair = matchAt(PROPERTY, script, offset);
    requireValue(pair, 'unsupported command arguments');
    const key = pair[1].startsWith('"') ? JSON.parse(pair[1]) : pair[1];
    requireValue(EXEC_KEYS.has(key) && !Object.hasOwn(args, key), 'unsupported command arguments');
    keys.push(pair[1]);
    args[key] = JSON.parse(pair[2]);
    offset = PROPERTY.lastIndex;
    if (script[offset] !== ',') {
      end = matchAt(EXEC_END, script, offset);
      break;
    }
    offset++;
  }
  requireValue(end, 'unsupported wrapper');
  const structured = Boolean(end[1]);
  requireValue(args.tty === undefined || (structured && !foreground && args.tty === false),
    'unsupported command arguments');
  if (EXEC_END.lastIndex < script.length) {
    requireValue(!structured && !foreground, 'unsupported wrapper');
    const wait = matchAt(WAIT, script, EXEC_END.lastIndex);
    requireValue(wait && wait.slice(1).every((value) => value === undefined || unsigned(Number(value))),
      'unsupported wait');
  }
  requireValue(shellString(args.cmd) && shellString(args.workdir) && isAbsolute(args.workdir),
    'invalid command or workdir');
  requireValue(args.login === undefined || typeof args.login === 'boolean', 'invalid login option');
  requireValue(args.login === undefined || args.login === login, 'resolved login differs from wrapper');
  if (foreground) {
    requireValue((args.login ?? false) === login && (workdir === '/' || !workdir.endsWith('/'))
      && Buffer.byteLength(workdir) < LINUX_PATH_MAX, 'invalid foreground login or workdir');
  }
  requireValue(args.workdir === workdir, 'resolved workdir differs from wrapper');
  requireValue(args.yield_time_ms === undefined || unsigned(args.yield_time_ms), 'invalid yield time');
  requireValue(args.max_output_tokens === undefined || unsigned(args.max_output_tokens), 'invalid token limit');
  if (structured) {
    requireValue(TERMINAL_KEYS.has(keys.join(',')), 'unsupported structured command arguments');
    requireValue(!login && !workdir.endsWith('/'), 'invalid structured login or workdir');
  }
  return structured;
}

function estimateTokens(bytes) {
  return Math.ceil(bytes / BYTES_PER_ESTIMATED_TOKEN);
}

function formatOutput(text, maxTokens) {
  if (maxTokens === undefined) return text;
  const size = Buffer.byteLength(text);
  const budget = maxTokens * BYTES_PER_ESTIMATED_TOKEN;
  if (size <= budget) return text;

  const bytes = Buffer.from(text);
  let head = Math.floor(budget / 2);
  let tail = size - (budget - head);
  // Move both cuts inward to a UTF-8 character boundary.
  const isContinuation = (byte) => (byte & UTF8_PREFIX_MASK) === UTF8_CONTINUATION_PREFIX;
  while (head > 0 && isContinuation(bytes[head])) head--;
  while (tail < size && isContinuation(bytes[tail])) tail++;

  const count = estimateTokens(size);
  const removed = estimateTokens(size - budget);
  let lines = text.endsWith('\n') ? 0 : 1;
  for (const _ of text.matchAll(/\n/g)) lines++;
  return `Warning: truncated output (original token count: ${count})\nTotal output lines: ${lines}\n\n`
    + `${bytes.toString('utf8', 0, head)}…${removed} tokens truncated…${bytes.toString('utf8', tail)}`;
}

function parseJSON(bytes) {
  try {
    return JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes));
  } catch {
    throw new Error('invalid UTF-8 JSON');
  }
}

function readJSON(stream, limit, delimiter) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let size = 0;
    const finish = () => {
      stream.off('data', receive);
      stream.off('end', end);
      stream.off('close', close);
      stream.off('error', fail);
    };
    const fail = (error) => {
      finish();
      reject(error);
    };
    const close = () => fail(new Error('message stream closed'));
    const complete = () => {
      finish();
      try {
        requireValue(size > 0, 'missing JSON message');
        resolve(parseJSON(Buffer.concat(chunks, size)));
      } catch (error) {
        reject(error);
      }
    };
    const end = () => {
      if (delimiter) fail(new Error('missing request delimiter'));
      else complete();
    };
    const receive = (chunk) => {
      size += chunk.length;
      if (size > limit) {
        fail(new Error('message exceeds byte limit'));
        stream.destroy();
        return;
      }
      chunks.push(chunk);
      if (delimiter) {
        const boundary = chunk.indexOf(delimiter);
        if (boundary === chunk.length - 1) complete();
        else if (boundary >= 0) fail(new Error('unexpected data after request'));
      }
    };
    stream.once('end', end);
    stream.once('close', close);
    stream.once('error', fail);
    stream.on('data', receive);
  });
}

function checkRequest(request) {
  requireValue(request && typeof request.script === 'string'
    && typeof request.login === 'boolean'
    && shellString(request.workdir) && isAbsolute(request.workdir)
    && normalize(request.workdir) === request.workdir, 'invalid request');
  requireValue(request.node_version === process.version, 'Node.js version does not match request');
  requireValue(unsigned(request.timeout_ms) && request.timeout_ms > 0
    && request.timeout_ms <= MAX_TIMER_MS, 'invalid timeout');
  requireValue(unsigned(request.max_output_bytes) && request.max_output_bytes <= MAX_CAPTURE_BYTES,
    'invalid capture limit');
  requireValue(request.foreground === undefined || request.foreground === true, 'invalid foreground marker');
  requireValue(!request.foreground || Object.keys(request).every((key) => FOREGROUND_FIELDS.has(key)),
    'unsupported foreground request fields');
}

async function run(request, native, clientSignal) {
  checkRequest(request);
  const structured = validate(request);
  const foreground = request.foreground === true;
  const evaluate = new AsyncFunction('tools', 'text', request.script);
  const controller = new AbortController();
  const signal = AbortSignal.any([native.signal, controller.signal, clientSignal]);
  const abort = (message) => controller.abort(new Error(message));
  const deadline = setTimeout(() => abort('command deadline exceeded'), request.timeout_ms);
  const output = [];
  let exitCode;
  let command;
  let capturedBytes = 0;
  let chunks = [];

  async function collect(yieldTime, maxTokens) {
    const started = structured ? performance.now() : undefined;
    const timer = new AbortController();
    const options = { signal: AbortSignal.any([timer.signal, signal]) };
    const interrupt = foreground
      ? once(signal, 'abort', { signal: timer.signal }).then(() => signal.throwIfAborted())
      : delay(yieldTime, undefined, options);
    try {
      await Promise.race([command.exited, interrupt]);
      if (command.exitCode !== undefined) {
        await Promise.race([command.closed, interrupt, delay(POST_EXIT_DRAIN_MS, undefined, options)]);
        exitCode = command.exitCode;
      }
    } finally {
      timer.abort();
    }
    signal.throwIfAborted();
    const elapsed = structured ? performance.now() - started : undefined;
    const decoded = Buffer.concat(chunks).toString('utf8');
    chunks = [];
    const part = formatOutput(decoded, maxTokens);
    if (structured) {
      requireValue(exitCode !== undefined, 'structured result requires a native exit');
      return {
        chunk_id: randomBytes(CHUNK_ID_BYTES).toString('hex'),
        wall_time_seconds: elapsed / MS_PER_SECOND,
        exit_code: exitCode,
        original_token_count: estimateTokens(Buffer.byteLength(decoded)),
        output: part,
      };
    }
    return exitCode === undefined ? { output: part, session_id: SESSION_ID } : { output: part };
  }

  const tools = {
    async exec_command({
      cmd, yield_time_ms = DEFAULT_EXEC_MS, max_output_tokens,
    }) {
      const capture = (chunk) => {
        if (signal.aborted) return;
        capturedBytes += chunk.length;
        if (capturedBytes > request.max_output_bytes) abort('command capture limit exceeded');
        else chunks.push(chunk);
      };
      signal.throwIfAborted();
      command = await native.start(cmd, request.workdir, request.login, capture);
      signal.throwIfAborted();
      return collect(Math.min(MAX_EXEC_MS, Math.max(MIN_EXEC_MS, yield_time_ms)), max_output_tokens);
    },
    write_stdin({ session_id, chars, yield_time_ms = MIN_EMPTY_WAIT_MS, max_output_tokens }) {
      requireValue(session_id === SESSION_ID && chars === '', 'unsupported wait');
      return collect(Math.min(MAX_EMPTY_WAIT_MS, Math.max(MIN_EMPTY_WAIT_MS, yield_time_ms)), max_output_tokens);
    },
  };
  try {
    await evaluate(tools, (value) => output.push(value));
    signal.throwIfAborted();
    requireValue(!foreground || (Number.isSafeInteger(exitCode)
      && output.length === 1 && typeof output[0] === 'string'), 'invalid foreground result');
    return { output, exit_code: exitCode ?? null };
  } catch (error) {
    if (command) await native.terminate(command);
    throw signal.reason ?? error;
  } finally {
    clearTimeout(deadline);
    if (command) command.capture = null;
  }
}

async function main() {
  let socket;
  try {
    const [path, ...extra] = process.argv.slice(2);
    requireValue(path && isAbsolute(path) && !extra.length, 'expected absolute supervisor socket path');
    const request = await readJSON(process.stdin, MAX_REQUEST_BYTES);
    checkRequest(request);
    const frame = `${JSON.stringify(request)}${REQUEST_DELIMITER}`;
    requireValue(Buffer.byteLength(frame) <= MAX_REQUEST_FRAME_BYTES, 'message exceeds byte limit');
    socket = createConnection({ path, allowHalfOpen: true });
    // Allow both the native start reply and the termination request to finish.
    socket.setTimeout(Math.min(MAX_TIMER_MS, request.timeout_ms + 2 * CONTROL_TIMEOUT_MS),
      () => socket.destroy(new Error('supervisor request deadline exceeded')));
    const reply = readJSON(socket, MAX_REPLY_BYTES);
    socket.write(frame);
    const result = await reply;
    if (typeof result?.error === 'string') throw new Error(result.error);
    requireValue(Array.isArray(result?.output) && result.output.every((value) => typeof value === 'string')
      && (result.exit_code === null || Number.isInteger(result.exit_code)), 'invalid supervisor reply');
    requireValue(!request.foreground || (result.output.length === 1 && Number.isSafeInteger(result.exit_code)),
      'invalid foreground supervisor reply');
    process.stdout.write(`${JSON.stringify(result)}\n`);
  } catch (error) {
    process.exitCode = 1;
    process.stdout.write(`${JSON.stringify({ error: error.message })}\n`);
  } finally {
    socket?.destroy();
  }
}

module.exports = {
  run, requireValue, parseJSON, readJSON, MAX_REQUEST_BYTES, MAX_REQUEST_FRAME_BYTES,
  REQUEST_DELIMITER, CONTROL_TIMEOUT_MS,
};
if (require.main === module) main();
