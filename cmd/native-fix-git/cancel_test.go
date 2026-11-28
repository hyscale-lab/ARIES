package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCanceledWriteQuarantinesGuest(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "file")
	os.WriteFile(dst, []byte("old"), 0600)
	// Instrument only the time of rename. The actual guest file program runs unmodified.
	shim := `import os,time
orig=os.replace
def pause(a,b):
 open(b+'.ready','w').close()
 while not os.path.exists(b+'.release'): time.sleep(.005)
 orig(a,b)
os.replace=pause
`
	os.WriteFile(filepath.Join(dir, "sitecustomize.py"), []byte(shim), 0600)
	var child *exec.Cmd
	var input io.WriteCloser
	ready := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/process.Process/Start":
			b, _ := io.ReadAll(r.Body)
			var p struct {
				Process struct {
					Cmd  string
					Args []string
				}
			}
			json.Unmarshal(b[5:], &p)
			child = exec.Command(p.Process.Cmd, p.Process.Args...)
			child.Env = append(os.Environ(), "PYTHONPATH="+dir)
			input, _ = child.StdinPipe()
			if err := child.Start(); err != nil {
				t.Error(err)
				return
			}
			close(ready)
			w.Header().Set("Content-Type", "application/connect+json")
			msg := `{"event":{"start":{"pid":1}}}`
			var h [5]byte
			binary.BigEndian.PutUint32(h[1:], uint32(len(msg)))
			w.Write(h[:])
			io.WriteString(w, msg)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/process.Process/SendInput":
			<-ready
			var p struct{ Input struct{ Stdin []byte } }
			json.NewDecoder(r.Body).Decode(&p)
			input.Write(p.Input.Stdin)
			io.WriteString(w, "{}")
		case "/process.Process/CloseStdin":
			<-ready
			input.Close()
			io.WriteString(w, "{}")
		}
	}))
	defer s.Close()
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	done := make(chan error, 1)
	g := guest{url: s.URL, client: s.Client(), sandbox: "borrowed"}
	go func() { _, err := g.WriteFile(ctx, dst, strings.NewReader("new"), 3); done <- err }()
	for {
		if _, err := os.Stat(dst + ".ready"); err == nil {
			break
		}
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			t.Fatal("guest did not reach rename")
		}
	}
	stop()
	if err := <-done; err == nil {
		t.Fatal("cancellation not returned")
	}
	os.WriteFile(dst+".release", nil, 0600)
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(dst)
	if string(data) != "new" || !g.quarantined.Load() {
		t.Fatal("uncertain guest was not quarantined", string(data))
	}
}
