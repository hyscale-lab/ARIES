// Package qwenaudio runs qwen-audio-agent's Gateway, a realtime voice
// frontend, inside a harness runtime and renders the files it reads.
package qwenaudio

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"

	"github.com/hyscale-lab/aries/pkg/core"
)

// FirstForwardPort is the first loopback port the forwarder binds for the
// frontend-direct condition; server i listens on FirstForwardPort+i.
const FirstForwardPort = 18100

// The pinned Gateway's frontend MCP loader (frontend-mcp-config.mjs) refuses a
// tool timeoutMs outside 100–30000 and more than eight servers or 64 tool
// policies per server, failing Gateway construction.
const (
	MaxFrontendToolTimeoutMs = 30000
	minFrontendToolTimeoutMs = 100
	maxFrontendServers       = 8
)

// Forward is one loopback listener in the harness runtime that relays to a
// task MCP server. The frontend's MCP client accepts plain HTTP only on
// loopback, so it reaches the sandbox's server through this relay.
type Forward struct {
	Name      string
	LocalPort int
	Target    string // host:port reachable from the harness runtime
	Path      string
	// TimeoutMs bounds one frontend call to this server's tools: the task's
	// TimeoutSeconds, capped at the Gateway's maximum, or that maximum when
	// the task sets none.
	TimeoutMs int
}

var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Forwards maps the task's streamable-HTTP MCP servers to loopback relays.
func Forwards(servers []core.MCPServerConfig) ([]Forward, error) {
	if len(servers) > maxFrontendServers {
		return nil, fmt.Errorf("the frontend accepts at most %d MCP servers, the task has %d", maxFrontendServers, len(servers))
	}
	forwards := make([]Forward, 0, len(servers))
	for index, server := range servers {
		if !toolNamePattern.MatchString(server.Name) {
			return nil, fmt.Errorf("frontend MCP server name %q is invalid", server.Name)
		}
		if server.URL == "" || server.Transport == "sse" {
			return nil, fmt.Errorf("frontend MCP server %q must be a streamable-http URL server", server.Name)
		}
		parsed, err := url.Parse(server.URL)
		if err != nil || parsed.Scheme != "http" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, fmt.Errorf("frontend MCP server %q needs a plain http URL", server.Name)
		}
		host, port := parsed.Hostname(), parsed.Port()
		if port == "" {
			port = "80"
		}
		if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 || !core.ValidEndpointHost(host) {
			return nil, fmt.Errorf("frontend MCP server %q address is invalid", server.Name)
		}
		path := parsed.EscapedPath()
		if path == "" {
			path = "/"
		}
		forwards = append(forwards, Forward{Name: server.Name, LocalPort: FirstForwardPort + index, Target: net.JoinHostPort(host, port), Path: path, TimeoutMs: frontendToolTimeoutMs(server.TimeoutSeconds)})
	}
	return forwards, nil
}

// frontendToolTimeoutMs is the per-call limit the frontend applies to one
// server's tools: the task's timeout, capped at the Gateway's maximum.
func frontendToolTimeoutMs(seconds int) int {
	if seconds <= 0 || seconds*1000 > MaxFrontendToolTimeoutMs {
		return MaxFrontendToolTimeoutMs
	}
	return max(seconds*1000, minFrontendToolTimeoutMs)
}

// FrontendMCPScript is a Node program run by the launcher before the
// Gateway starts. The frontend exposes only tools a config lists by name, and
// a task's tool names are the benchmark's business, so it lists each relayed
// server's tools over streamable HTTP (initialize, then every tools/list page)
// and writes the versioned file QWEN_AUDIO_FRONTEND_MCP_CONFIG names.
// Arguments: the output path, then one "name=timeoutMs=localPort/path" per
// server. An SSE reply is decoded per event (its data lines joined) and
// matched to the request by JSON-RPC id.
const FrontendMCPScript = `'use strict';
const fs = require('fs');
const [out, ...specs] = process.argv.slice(2);
function sseMessages(text) {
  const messages = [];
  for (const event of text.replace(/\r\n?/g, '\n').split('\n\n')) {
    const data = [];
    for (const line of event.split('\n')) {
      if (line === 'data') data.push('');
      else if (line.startsWith('data:')) data.push(line.slice(line.startsWith('data: ') ? 6 : 5));
    }
    if (data.length === 0) continue;
    const payload = data.join('\n');
    if (!payload.trim()) continue;
    try { messages.push(JSON.parse(payload)); } catch (error) { /* not a JSON-RPC message */ }
  }
  return messages;
}
async function rpc(url, session, id, method, params) {
  const headers = { 'content-type': 'application/json', accept: 'application/json, text/event-stream' };
  if (session) headers['mcp-session-id'] = session;
  const body = id === undefined ? { jsonrpc: '2.0', method, params } : { jsonrpc: '2.0', id, method, params };
  const response = await fetch(url, { method: 'POST', headers, body: JSON.stringify(body), signal: AbortSignal.timeout(10000) });
  if (!response.ok && response.status !== 202) throw new Error(method + ' HTTP ' + response.status);
  const text = await response.text();
  const messages = (response.headers.get('content-type') || '').includes('text/event-stream') ? sseMessages(text) : (text.trim() ? [JSON.parse(text)] : []);
  const nextSession = response.headers.get('mcp-session-id') || session;
  if (id === undefined) return { result: null, session: nextSession };
  const message = messages.find((m) => m && m.id === id);
  if (!message) throw new Error(method + ': no reply');
  if (message.error) throw new Error(method + ': ' + JSON.stringify(message.error));
  return { result: message.result, session: nextSession };
}
async function tools(url) {
  for (let attempt = 0; ; attempt++) {
    try {
      const init = await rpc(url, null, 1, 'initialize', { protocolVersion: '2025-03-26', capabilities: {}, clientInfo: { name: 'aries', version: '1' } });
      await rpc(url, init.session, undefined, 'notifications/initialized', {});
      const names = new Set();
      let cursor;
      for (let page = 0; ; page++) {
        if (page >= 100) throw new Error('tools/list kept returning nextCursor');
        const listed = await rpc(url, init.session, 2 + page, 'tools/list', cursor === undefined ? {} : { cursor });
        for (const tool of listed.result.tools) names.add(tool.name);
        cursor = listed.result.nextCursor;
        if (cursor === undefined || cursor === null || cursor === '') return [...names];
      }
    } catch (error) {
      if (attempt >= 30) throw error;
      await new Promise((resolve) => setTimeout(resolve, 1000));
    }
  }
}
(async () => {
  const config = { version: 1, servers: {} };
  for (const spec of specs) {
    const m = /^([A-Za-z0-9_-]{1,64})=(\d+)=(\d+)(\/\S*)$/.exec(spec);
    if (!m) throw new Error('bad spec ' + spec);
    const timeoutMs = Number(m[2]);
    if (!Number.isInteger(timeoutMs) || timeoutMs < 100 || timeoutMs > 30000) throw new Error(m[1] + ' timeout ' + m[2] + ' ms is outside 100-30000');
    const url = 'http://127.0.0.1:' + m[3] + m[4];
    const names = await tools(url);
    if (names.length === 0) throw new Error(m[1] + ' lists no tools');
    if (names.length > 64) throw new Error(m[1] + ' lists ' + names.length + ' tools; the frontend accepts at most 64');
    const enabled = {};
    for (const name of names) enabled[name] = { enabled: true, timeoutMs };
    config.servers[m[1]] = { enabled: true, transport: { type: 'streamable-http', url }, tools: enabled };
  }
  fs.writeFileSync(out, JSON.stringify(config, null, 2) + '\n', { mode: 0o600 });
})().catch((error) => { console.error('ARIES frontend MCP discovery: ' + error.message); process.exit(1); });
`

// FrontendMCPArgs returns FrontendMCPScript's server arguments.
func FrontendMCPArgs(forwards []Forward) []string {
	args := make([]string, 0, len(forwards))
	for _, forward := range forwards {
		args = append(args, forward.Name+"="+strconv.Itoa(forward.TimeoutMs)+"="+strconv.Itoa(forward.LocalPort)+forward.Path)
	}
	return args
}

// ForwarderScript is a Node program that relays each "localPort=host:port"
// argument from loopback to its target. Node is already in the image for the
// Gateway; the relay has no state and exits with the runtime.
const ForwarderScript = `'use strict';
const net = require('net');
for (const spec of process.argv.slice(2)) {
  const m = /^(\d+)=([^:]+):(\d+)$/.exec(spec);
  if (!m) { console.error('ARIES forwarder: bad spec ' + spec); process.exit(2); }
  const [, local, host, port] = m;
  net.createServer((client) => {
    const upstream = net.connect(Number(port), host);
    client.pipe(upstream).pipe(client);
    const close = () => { client.destroy(); upstream.destroy(); };
    client.on('error', close); upstream.on('error', close);
  }).on('error', (e) => { console.error('ARIES forwarder: ' + e.message); process.exit(1); })
    .listen(Number(local), '127.0.0.1');
}
`

// ForwarderArgs returns the forwarder's arguments for forwards.
func ForwarderArgs(forwards []Forward) []string {
	args := make([]string, 0, len(forwards))
	for _, forward := range forwards {
		args = append(args, strconv.Itoa(forward.LocalPort)+"="+forward.Target)
	}
	return args
}
