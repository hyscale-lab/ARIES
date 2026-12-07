package qwenaudio

import (
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

func TestForwardsRelayEachTaskServerFromLoopback(t *testing.T) {
	forwards, err := Forwards([]core.MCPServerConfig{
		{Name: "fdbv3", URL: "http://172.18.0.5:8765/mcp", Transport: "streamable-http"},
		{Name: "other", URL: "http://sandbox-1:80"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Forward{
		{Name: "fdbv3", LocalPort: FirstForwardPort, Target: "172.18.0.5:8765", Path: "/mcp"},
		{Name: "other", LocalPort: FirstForwardPort + 1, Target: "sandbox-1:80", Path: "/"},
	}
	if len(forwards) != len(want) || forwards[0] != want[0] || forwards[1] != want[1] {
		t.Fatalf("forwards = %#v, want %#v", forwards, want)
	}
	if args := ForwarderArgs(forwards); len(args) != 2 || args[0] != "18100=172.18.0.5:8765" {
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
}

func TestFrontendMCPArgsNameEachRelay(t *testing.T) {
	args := FrontendMCPArgs([]Forward{{Name: "fdbv3", LocalPort: 18100, Target: "h:8765", Path: "/mcp"}})
	if len(args) != 1 || args[0] != "fdbv3=18100/mcp" {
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
