#!/usr/bin/env node
// The guest side of configuration injection: the VM's stand-in for the
// "copy files into the runtime" step ARIES does with `kubectl exec` or
// `docker cp` for a container. aries-init starts it before the gateway, so it
// is already running (and warm) in a snapshot.
//
// It listens on the guest's private network (the tap to its host) and serves:
//   POST /files  {"files": {"<name>": {"content": "<base64>", "mode": 384}}}
//                writes each file into /run/aries atomically (temporary file,
//                then rename), owned by the gateway's user; names are plain
//                file names, nothing else
//   POST /clock  {"epoch_ms": <host time>}
//                sets the guest's wall clock: a restored guest's clock still
//                reads the time its snapshot was taken
//   POST /reseed
//                raises /dev/sysgenid's counter, so that snapshot-safe OpenSSL
//                reseeds in every process; to be called first after a restore
//   POST /secrets-reload  {"token": "<the gateway's current token>"}
//                asks the running gateway to re-resolve its secret references
//                (the secrets.reload RPC) through OpenClaw's own gateway
//                client; with "cli": true, runs `openclaw secrets reload` as
//                the gateway's user instead
//   POST /read  {"paths": [...]}
//                returns a few fixed files that should differ between clones
//                (boot id, a kernel UUID, the gateway's device identity) and
//                random values from this Node process
//   POST /tls-hello  {"host": "<address>", "port": <port>}
//                starts a TLS connection from this Node process, so the host
//                can compare the clones' ClientHello messages
//   GET  /ls?dir=<path under /home/node/.openclaw>
//                lists files with sizes, for checks after a task
// Every request must carry the agent token from the configuration drive
// (/aries/cfg/agent.token) as "Authorization: Bearer <token>".
"use strict";
const fs = require("fs");
const http = require("http");
const path = require("path");
const {execFileSync} = require("child_process");

const PORT = 18800;
const RUNTIME = "/run/aries";
const STATE = "/home/node/.openclaw";
const UID = 1000;
const READABLE = new Set(["/proc/sys/kernel/random/boot_id", "/proc/sys/kernel/random/uuid",
  "/home/node/.openclaw/identity/device.json"]);
const token = fs.readFileSync("/aries/cfg/agent.token", "utf8").trim();

// OpenClaw's gateway client reads configuration and state as the gateway's
// user would. Loaded now, so that it is already in memory in a snapshot.
process.env.HOME = "/home/node";
process.env.OPENCLAW_CONFIG_PATH = `${RUNTIME}/openclaw.json`;
const DIST = "/app/dist";
const gatewayClient = (async () => {
  const name = fs.readdirSync(DIST).find((file) => /^call-.*\.js$/.test(file) &&
    fs.readFileSync(path.join(DIST, file), "utf8").includes("async function callGateway(opts)"));
  const module = await import(path.join(DIST, name));
  // The bundle exports callGateway under a short alias: find it by name.
  return Object.values(module).find((value) => typeof value === "function" && value.name === "callGateway");
})();
gatewayClient.catch((error) => console.log(`aries-agent: no gateway client: ${error}`));

async function secretsReload(opts) {
  const begin = Date.now();
  if (opts.cli) {
    try {
      const out = execFileSync("setpriv", ["--reuid=1000", "--regid=1000", "--init-groups", "env", "HOME=/home/node",
        `OPENCLAW_CONFIG_PATH=${RUNTIME}/openclaw.json`, "openclaw", "secrets", "reload"],
        {encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], timeout: 60000});
      return {ms: Date.now() - begin, output: out.slice(-2000)};
    } catch (error) {
      return {ms: Date.now() - begin, error: String(error.message || error).slice(-2000)};
    }
  }
  try {
    const callGateway = await gatewayClient;
    const result = await callGateway({method: "secrets.reload", token: opts.token, scopes: ["operator.admin"],
      url: "ws://127.0.0.1:18789", timeoutMs: 30000});
    return {ms: Date.now() - begin, result};
  } catch (error) {
    // The gateway closes its connections when its auth changes, which can
    // happen before the reply arrives.
    return {ms: Date.now() - begin, error: String(error.message || error).slice(-1000)};
  }
}

function reply(res, status, body) {
  const data = JSON.stringify(body);
  res.writeHead(status, {"Content-Type": "application/json", "Content-Length": Buffer.byteLength(data)});
  res.end(data);
}

function writeFiles(files) {
  const written = [];
  for (const [name, spec] of Object.entries(files)) {
    if (name !== path.basename(name) || name.startsWith(".")) throw new Error(`bad file name ${name}`);
    const target = path.join(RUNTIME, name);
    const tmp = path.join(RUNTIME, `.${name}.tmp`);
    fs.writeFileSync(tmp, Buffer.from(spec.content, "base64"), {mode: spec.mode ?? 0o600});
    fs.chownSync(tmp, UID, UID);
    fs.renameSync(tmp, target);
    written.push(name);
  }
  return written;
}

function list(dir) {
  const root = path.resolve(STATE, dir || ".");
  if (root !== STATE && !root.startsWith(STATE + "/")) throw new Error("outside the state directory");
  const out = [];
  const walk = (d) => {
    for (const entry of fs.readdirSync(d, {withFileTypes: true})) {
      const p = path.join(d, entry.name);
      try {
        if (entry.isDirectory()) walk(p);
        else out.push({path: path.relative(STATE, p), size: fs.statSync(p).size});
      } catch (error) {
        // The gateway writes with temporary files and renames: skip one that
        // vanished between the listing and the stat.
        if (error.code !== "ENOENT") throw error;
      }
    }
  };
  walk(root);
  return out;
}

http.createServer((req, res) => {
  if (req.headers.authorization !== `Bearer ${token}`) return reply(res, 401, {error: "unauthorized"});
  const url = new URL(req.url, "http://guest");
  if (req.method === "POST" && url.pathname === "/files") {
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      try {
        reply(res, 200, {written: writeFiles(JSON.parse(body).files), at: Date.now()});
      } catch (error) {
        reply(res, 400, {error: String(error.message || error)});
      }
    });
    return;
  }
  if (req.method === "POST" && url.pathname === "/clock") {
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      try {
        const before = Date.now();
        const ms = Number(JSON.parse(body).epoch_ms);
        if (!Number.isFinite(ms)) throw new Error("epoch_ms must be a number");
        execFileSync("date", ["-u", "-s", `@${(ms / 1000).toFixed(3)}`], {stdio: "ignore"});
        reply(res, 200, {before, after: Date.now()});
      } catch (error) {
        reply(res, 400, {error: String(error.message || error)});
      }
    });
    return;
  }
  if (req.method === "POST" && url.pathname === "/reseed") {
    try {
      return reply(res, 200, JSON.parse(execFileSync("/usr/local/sbin/sysgenid-bump", {encoding: "utf8"})));
    } catch (error) {
      return reply(res, 500, {error: String(error.message || error)});
    }
  }
  if (req.method === "POST" && url.pathname === "/secrets-reload") {
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => secretsReload(body ? JSON.parse(body) : {}).then((result) => reply(res, 200, result)));
    return;
  }
  if (req.method === "POST" && url.pathname === "/read") {
    // For clone checks: a few files that should differ between clones, and
    // a UUID from this (snapshotted) Node process.
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      const files = {};
      for (const p of JSON.parse(body).paths || []) {
        if (!READABLE.has(p)) continue;
        try {
          files[p] = fs.readFileSync(p, "utf8");
        } catch (error) {
          files[p] = "";
        }
      }
      const crypto = require("crypto");
      // randomUUID() draws from Node's cache of random bytes; the other two
      // come straight from OpenSSL's generator.
      reply(res, 200, {files, node_uuid: crypto.randomUUID(),
        node_uuid_uncached: crypto.randomUUID({disableEntropyCache: true}),
        openssl_bytes: crypto.randomBytes(16).toString("hex"),
        math_random: Math.random()});
    });
    return;
  }
  if (req.method === "POST" && url.pathname === "/tls-hello") {
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      const {host, port} = JSON.parse(body);
      // The listener only reads the ClientHello and hangs up.
      const socket = require("tls").connect({host, port, rejectUnauthorized: false, timeout: 10000});
      let replied = false;
      const done = (how) => {
        if (replied) return;
        replied = true;
        socket.destroy();
        reply(res, 200, {ended: String(how)});
      };
      socket.on("error", (error) => done(error.code || error.message));
      socket.on("timeout", () => done("timeout"));
      socket.on("close", () => done("closed"));
    });
    return;
  }
  if (req.method === "GET" && url.pathname === "/ls") {
    try {
      return reply(res, 200, {files: list(url.searchParams.get("dir"))});
    } catch (error) {
      return reply(res, 400, {error: String(error.message || error)});
    }
  }
  reply(res, 404, {error: "not found"});
}).listen(PORT, "0.0.0.0", () => console.log(`aries-agent: listening on ${PORT}`));
