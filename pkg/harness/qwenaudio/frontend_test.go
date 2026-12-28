package qwenaudio

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

func TestForwardsRelayEachTaskServerFromLoopback(t *testing.T) {
	forwards, err := Forwards([]core.MCPServerConfig{
		{Name: "fdbv3", URL: "http://172.18.0.5:8765/mcp", Transport: "streamable-http", TimeoutSeconds: 5},
		{Name: "other", URL: "http://sandbox-1:80"},
		{Name: "slow", URL: "http://sandbox-1:81/mcp", TimeoutSeconds: 60},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The task's timeout per server, capped at the pinned Gateway's 30 s
	// maximum, which is also the limit when the task sets none.
	want := []Forward{
		{Name: "fdbv3", LocalPort: FirstForwardPort, Target: "172.18.0.5:8765", Path: "/mcp", TimeoutMs: 5000},
		{Name: "other", LocalPort: FirstForwardPort + 1, Target: "sandbox-1:80", Path: "/", TimeoutMs: 30000},
		{Name: "slow", LocalPort: FirstForwardPort + 2, Target: "sandbox-1:81", Path: "/mcp", TimeoutMs: 30000},
	}
	if len(forwards) != len(want) || forwards[0] != want[0] || forwards[1] != want[1] || forwards[2] != want[2] {
		t.Fatalf("forwards = %#v, want %#v", forwards, want)
	}
	if args := ForwarderArgs(forwards); len(args) != 3 || args[0] != "18100=172.18.0.5:8765" {
		t.Fatalf("forwarder args = %v", args)
	}
	for name, server := range map[string]core.MCPServerConfig{
		"sse":         {Name: "a", URL: "http://h:1/sse", Transport: "sse"},
		"stdio":       {Name: "a", Command: "server"},
		"https":       {Name: "a", URL: "https://h:1/mcp"},
		"credentials": {Name: "a", URL: "http://u:p@h:1/mcp"},
		"bad name":    {Name: "a b", URL: "http://h:1/mcp"},
	} {
		if _, err := Forwards([]core.MCPServerConfig{server}); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
	nine := make([]core.MCPServerConfig, 9)
	for i := range nine {
		nine[i] = core.MCPServerConfig{Name: "s" + strconv.Itoa(i), URL: "http://h:1/mcp"}
	}
	if _, err := Forwards(nine); err == nil {
		t.Error("nine servers accepted; the pinned Gateway refuses more than eight")
	}
}

func TestFrontendMCPArgsNameEachRelay(t *testing.T) {
	args := FrontendMCPArgs([]Forward{{Name: "fdbv3", LocalPort: 18100, Target: "h:8765", Path: "/mcp", TimeoutMs: 30000}})
	if len(args) != 1 || args[0] != "fdbv3=30000=18100/mcp" {
		t.Fatalf("args = %v", args)
	}
}

func TestForwarderScriptRelaysBytes(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		for {
			conn, err := upstream.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	local := probe.Addr().(*net.TCPAddr).Port
	probe.Close()
	script := filepath.Join(t.TempDir(), "forward.js")
	if err := os.WriteFile(script, []byte(ForwarderScript), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, script, strconv.Itoa(local)+"="+upstream.Addr().String())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var conn net.Conn
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if conn, err = net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(local)); err == nil {
			break
		}
	}
	if conn == nil {
		t.Fatalf("forwarder never listened: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 4)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(conn, reply); err != nil || string(reply) != "ping" {
		t.Fatalf("relay reply %q, %v", reply, err)
	}
}

// fakeMCP is a streamable-HTTP MCP server whose replies are SSE events with
// each JSON-RPC message split over several data lines, and whose tools/list
// spans two pages.
func fakeMCP(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if request.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if request.Method != "initialize" && r.Header.Get("mcp-session-id") != "s1" {
			http.Error(w, "no session", http.StatusBadRequest)
			return
		}
		var result string
		switch request.Method {
		case "initialize":
			w.Header().Set("mcp-session-id", "s1")
			result = `{"protocolVersion":"2025-03-26","capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"1"}}`
		case "tools/list":
			if strings.Contains(string(request.Params), `"cursor":"page-2"`) {
				result = `{"tools":[{"name":"book_flight","inputSchema":{"type":"object"}}]}`
			} else {
				result = `{"tools":[{"name":"search_flights","inputSchema":{"type":"object"}}],"nextCursor":"page-2"}`
			}
		default:
			http.Error(w, "unexpected "+request.Method, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		reply := `{"jsonrpc":"2.0",` + "\n" + `"id":` + strconv.Itoa(*request.ID) + `,` + "\n" + `"result":` + result + `}`
		var body strings.Builder
		body.WriteString(": keepalive\n\nevent: message\n")
		for _, line := range strings.Split(reply, "\n") {
			body.WriteString("data: " + line + "\n")
		}
		body.WriteString("\n")
		_, _ = io.WriteString(w, body.String())
	}))
}

func TestFrontendMCPScriptJoinsSSEDataLinesAndFollowsCursors(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	server := fakeMCP(t)
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script, out := filepath.Join(dir, "mcp.js"), filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(script, []byte(FrontendMCPScript), 0o600); err != nil {
		t.Fatal(err)
	}
	args := FrontendMCPArgs([]Forward{{Name: "fdbv3", LocalPort: mustAtoi(t, parsed.Port()), Path: "/mcp", TimeoutMs: 20000}})
	if output, err := exec.Command(node, append([]string{script, out}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("discovery failed: %v\n%s", err, output)
	}
	var config struct {
		Version int `json:"version"`
		Servers map[string]struct {
			Enabled   bool `json:"enabled"`
			Transport struct {
				Type string `json:"type"`
				URL  string `json:"url"`
			} `json:"transport"`
			Tools map[string]struct {
				Enabled   bool `json:"enabled"`
				TimeoutMs int  `json:"timeoutMs"`
			} `json:"tools"`
		} `json:"servers"`
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	fdb := config.Servers["fdbv3"]
	if config.Version != 1 || !fdb.Enabled || fdb.Transport.Type != "streamable-http" || fdb.Transport.URL != "http://127.0.0.1:"+parsed.Port()+"/mcp" || len(fdb.Tools) != 2 {
		t.Fatalf("config:\n%s", data)
	}
	for _, name := range []string{"search_flights", "book_flight"} {
		if tool := fdb.Tools[name]; !tool.Enabled || tool.TimeoutMs != 20000 {
			t.Fatalf("tool %s = %+v in\n%s", name, tool, data)
		}
	}
	// A timeout the pinned Gateway would refuse fails discovery, not Gateway start.
	bad := FrontendMCPArgs([]Forward{{Name: "fdbv3", LocalPort: mustAtoi(t, parsed.Port()), Path: "/mcp", TimeoutMs: 60000}})
	if output, err := exec.Command(node, append([]string{script, filepath.Join(dir, "bad.json")}, bad...)...).CombinedOutput(); err == nil {
		t.Fatalf("a 60000 ms timeout was written:\n%s", output)
	}
}

func mustAtoi(t *testing.T, text string) int {
	t.Helper()
	number, err := strconv.Atoi(text)
	if err != nil {
		t.Fatal(err)
	}
	return number
}
