package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/harness"
)

// mcpProbeTimeout bounds the whole probe of a task's MCP servers, retries
// included.
const mcpProbeTimeout = 60 * time.Second

// mcpProbeScript completes an MCP handshake with each task server over
// streamable HTTP (initialize, then every tools/list page), as DSH's native
// client will, and fails unless each lists at least one tool. A server still
// starting is retried for a while. Argument: a JSON array of
// {name, url, headers}. An SSE reply is decoded per event and matched to the
// request by JSON-RPC id.
const mcpProbeScript = `'use strict';
const servers = JSON.parse(process.argv[1]);
function sseMessages(text) {
  const messages = [];
  for (const event of text.replace(/\r\n?/g, '\n').split('\n\n')) {
    const data = [];
    for (const line of event.split('\n')) {
      if (line === 'data') data.push('');
      else if (line.startsWith('data:')) data.push(line.slice(line.startsWith('data: ') ? 6 : 5));
    }
    const payload = data.join('\n');
    if (!payload.trim()) continue;
    try { messages.push(JSON.parse(payload)); } catch (error) { /* not a JSON-RPC message */ }
  }
  return messages;
}
async function rpc(server, session, id, method, params) {
  const headers = Object.assign({}, server.headers || {}, { 'content-type': 'application/json', accept: 'application/json, text/event-stream' });
  if (session) headers['mcp-session-id'] = session;
  const body = id === undefined ? { jsonrpc: '2.0', method, params } : { jsonrpc: '2.0', id, method, params };
  const response = await fetch(server.url, { method: 'POST', headers, body: JSON.stringify(body), signal: AbortSignal.timeout(10000) });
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
async function countTools(server) {
  const init = await rpc(server, null, 1, 'initialize', { protocolVersion: '2025-03-26', capabilities: {}, clientInfo: { name: 'aries', version: '1' } });
  await rpc(server, init.session, undefined, 'notifications/initialized', {});
  let count = 0;
  let cursor;
  for (let page = 0; ; page++) {
    if (page >= 100) throw new Error('tools/list kept returning nextCursor');
    const listed = await rpc(server, init.session, 2 + page, 'tools/list', cursor === undefined ? {} : { cursor });
    count += (listed.result.tools || []).length;
    cursor = listed.result.nextCursor;
    if (cursor === undefined || cursor === null || cursor === '') return count;
  }
}
(async () => {
  for (const server of servers) {
    for (let attempt = 0; ; attempt++) {
      try {
        const count = await countTools(server);
        if (count === 0) throw new Error('lists no tools');
        console.log(server.name + ': ' + count + ' tools');
        break;
      } catch (error) {
        if (attempt >= 20) throw new Error(server.name + ': ' + error.message);
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
    }
  }
})().catch((error) => { console.error('ARIES DSH task MCP probe: ' + error.message); process.exit(1); });
`

// probeTaskMCPServers has the running DSH runtime complete an MCP handshake
// with each task server before DSH starts. DSH's startup policy treats a
// failed MCP client entry as optional: it warns and runs the turn without
// that server's tools, which would let a task run without the tools it is
// about. The probe runs in DSH's own runtime, so it meets the network DSH
// will.
func probeTaskMCPServers(ctx context.Context, runtime deployment.Deployment, id string, servers []core.MCPServerConfig) error {
	if len(servers) == 0 {
		return nil
	}
	type probeServer struct {
		Name    string            `json:"name"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers,omitempty"`
	}
	probe := make([]probeServer, 0, len(servers))
	for _, server := range servers {
		probe = append(probe, probeServer{Name: server.Name, URL: server.URL, Headers: server.Headers})
	}
	arg, err := json.Marshal(probe)
	if err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, mcpProbeTimeout)
	defer cancel()
	result, err := runtime.Exec(probeCtx, id, core.Command{Path: "/usr/local/bin/node", Args: []string{"-e", mcpProbeScript, string(arg)}, OutputLimitBytes: 64 << 10})
	if err != nil {
		return fmt.Errorf("probe DSH task MCP servers: %w", err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("a task MCP server did not complete an MCP handshake from the DSH runtime, so DSH would run without its tools: %s", harness.ProbeOutputTail(result))
	}
	return nil
}
