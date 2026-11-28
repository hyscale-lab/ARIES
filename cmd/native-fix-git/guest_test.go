package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"github.com/hyscale-lab/aries/pkg/core"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBorrowedExec(t *testing.T) {
	var ops []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Access-Token") != "secret" || r.Header.Get("x-agentenv-sandbox-id") != "bound" {
			t.Error("wrong binding")
		}
		ops = append(ops, r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/process.Process/Start":
			var m struct {
				Process struct {
					Cmd, Cwd string
					Args     []string
				}
				Stdin bool
			}
			if len(b) < 5 || json.Unmarshal(b[5:], &m) != nil || m.Process.Cmd != "/bin/bash" || m.Process.Cwd != "/app/personal-site" || len(m.Process.Args) != 3 || m.Process.Args[0] != "-l" || !m.Stdin {
				t.Error("lost command fields")
			}
			w.Header().Set("Content-Type", "application/connect+json")
			for _, v := range []string{`{"event":{"start":{"pid":7}}}`, `{"event":{"data":{"stdout":"YQ=="}}}`, `{"event":{"data":{"stderr":"Yg=="}}}`, `{"event":{"end":{"exited":true,"exitCode":7,"error":"exit status 7"}}}`} {
				h := make([]byte, 5)
				binary.BigEndian.PutUint32(h[1:], uint32(len(v)))
				w.Write(h)
				io.WriteString(w, v)
			}
		case "/process.Process/SendInput":
			if !bytes.Contains(b, []byte(`"stdin":"AAE="`)) {
				t.Error("wrong stdin")
			}
			io.WriteString(w, "{}")
		case "/process.Process/CloseStdin":
			io.WriteString(w, "{}")
		default:
			t.Errorf("unknown route %s", r.URL.Path)
		}
	}))
	defer s.Close()
	g := guest{url: s.URL, sandbox: "bound", token: "secret", client: s.Client()}
	var out, stderr bytes.Buffer
	res, err := g.ExecStream(context.Background(), core.Command{Path: "/bin/bash", Args: []string{"-l", "-c", "x"}, Dir: g.Workdir()}, bytes.NewReader([]byte{0, 1}), &out, &stderr)
	if err != nil || res.ExitCode != 7 || out.String() != "a" || stderr.String() != "b" || len(ops) != 3 || ops[2] != "/process.Process/CloseStdin" {
		t.Fatal(res, err, ops)
	}
}
