package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestFailedInitializationLeavesNoSession(t *testing.T) {
	var sessions sync.Map
	handler := newHandler(nil, &sessions)
	request := func(method, id, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Mcp-Session-Id", id)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	live := request(http.MethodPost, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	id := live.Header().Get("Mcp-Session-Id")
	if id == "" || !strings.Contains(live.Body.String(), `"result"`) {
		t.Fatal(live.Code, live.Body)
	}
	for range 32 {
		failed := request(http.MethodPost, "", `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"clientInfo":42}}`)
		if failed.Code == http.StatusOK && !strings.Contains(failed.Body.String(), `"error"`) {
			t.Fatal("invalid initialization succeeded", failed.Body)
		}
	}
	count := 0
	sessions.Range(func(_, _ any) bool { count++; return true })
	if _, ok := sessions.Load(id); !ok || count != 1 {
		t.Fatalf("live session present=%v, registered sessions=%d; want true, 1", ok, count)
	}
	if w := request(http.MethodDelete, id, ""); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	sessions.Range(func(id, _ any) bool { t.Errorf("retained session %v", id); return true })
}
