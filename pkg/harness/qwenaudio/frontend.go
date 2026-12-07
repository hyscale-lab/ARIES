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

// Forward is one loopback listener in the harness runtime that relays to a
// task MCP server. The frontend's MCP client accepts plain HTTP only on
// loopback, so it reaches the sandbox's server through this relay.
type Forward struct {
	Name      string
	LocalPort int
	Target    string // host:port reachable from the harness runtime
	Path      string
}

var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Forwards maps the task's streamable-HTTP MCP servers to loopback relays.
func Forwards(servers []core.MCPServerConfig) ([]Forward, error) {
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
		forwards = append(forwards, Forward{Name: server.Name, LocalPort: FirstForwardPort + index, Target: net.JoinHostPort(host, port), Path: path})
	}
	return forwards, nil
}

// FrontendMCPScript is a Node program run by the launcher before the
// Gateway starts. The frontend exposes only tools a config lists by name, and
// a task's tool names are the benchmark's business, so it lists each relayed
// server's tools over streamable HTTP (initialize, then tools/list) and writes
// the versioned file QWEN_AUDIO_FRONTEND_MCP_CONFIG names. Arguments: the
// output path, the per-tool timeout in milliseconds, then one
// "name=localPort/path" per server.
const FrontendMCPScript = `'use strict';
const fs = require('fs');
const [out, timeoutText, ...specs] = process.argv.slice(2);
const timeoutMs = Number(timeoutText);
async function rpc(url, session, id, method, params) {
  const headers = { 'content-type': 'application/json', accept: 'application/json, text/event-stream' };
  if (session) headers['mcp-session-id'] = session;
  const body = id === undefined ? { jsonrpc: '2.0', method, params } : { jsonrpc: '2.0', id, method, params };
  const response = await fetch(url, { method: 'POST', headers, body: JSON.stringify(body), signal: AbortSignal.timeout(10000) });
  if (!response.ok && response.status !== 202) throw new Error(method + ' HTTP ' + response.status);
  const text = await response.text();
  let message = null;
  if ((response.headers.get('content-type') || '').includes('text/event-stream')) {
    for (const line of text.split('\n')) {
      if (line.startsWith('data:')) { const parsed = JSON.parse(line.slice(5)); if (parsed.id === id) message = parsed; }
    }
  } else if (text.trim()) {
    message = JSON.parse(text);
  }
  if (message && message.error) throw new Error(method + ': ' + JSON.stringify(message.error));
  return { result: message && message.result, session: response.headers.get('mcp-session-id') || session };
}
async function tools(url) {
  for (let attempt = 0; ; attempt++) {
    try {
      const init = await rpc(url, null, 1, 'initialize', { protocolVersion: '2025-03-26', capabilities: {}, clientInfo: { name: 'aries', version: '1' } });
      await rpc(url, init.session, undefined, 'notifications/initialized', {});
      const listed = await rpc(url, init.session, 2, 'tools/list', {});
      return listed.result.tools.map((tool) => tool.name);
    } catch (error) {
      if (attempt >= 30) throw error;
      await new Promise((resolve) => setTimeout(resolve, 1000));
    }
  }
}
(async () => {
  const config = { version: 1, servers: {} };
  for (const spec of specs) {
    const m = /^([A-Za-z0-9_-]{1,64})=(\d+)(\/[^\s]*)$/.exec(spec);
    if (!m) throw new Error('bad spec ' + spec);
    const url = 'http://127.0.0.1:' + m[2] + m[3];
    const names = await tools(url);
    if (names.length === 0) throw new Error(m[1] + ' lists no tools');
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
		args = append(args, forward.Name+"="+strconv.Itoa(forward.LocalPort)+forward.Path)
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
