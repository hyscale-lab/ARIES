package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const testToken = "private-token"

var allCapabilities = []string{
	"input.audio", "input.text", "input.image", "playback.receipts", "tasks.commands",
	"permissions.respond", "tasks.input.respond", "conversation.history", "session.heartbeat",
	"session.takeover", "session.replay",
}

// fakeGateway serves one WebSocket per test with a scripted handler.
func fakeGateway(t *testing.T, handle func(conn *websocket.Conn, request *http.Request)) string {
	t.Helper()
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != RealtimePath {
			t.Errorf("path %q", r.URL.Path)
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()
		handle(conn, r)
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http") + RealtimePath
}

// acceptHello answers session.hello with the intersection of requested and
// supported capabilities, as the Gateway does.
func acceptHello(t *testing.T, conn *websocket.Conn, supported []string) map[string]any {
	t.Helper()
	hello := readJSON(t, conn)
	if hello == nil {
		return nil
	}
	available := map[string]bool{}
	for _, capability := range supported {
		available[capability] = true
	}
	negotiated := []string{}
	requested, _ := hello["capabilities"].([]any)
	for _, value := range requested {
		if capability, _ := value.(string); available[capability] {
			negotiated = append(negotiated, capability)
		}
	}
	writeJSON(t, conn, map[string]any{
		"type": "session.ready", "event_id": "evt_gateway_ready", "request_event_id": hello["event_id"],
		"protocol_version": "7.0.0", "session_id": "main", "capabilities": negotiated,
		"connection": map[string]any{"lease_generation": 3, "replaced": false},
	})
	return hello
}

func readJSON(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var message map[string]any
	if err := conn.ReadJSON(&message); err != nil {
		t.Errorf("server read: %v", err)
		return nil
	}
	return message
}

func writeJSON(t *testing.T, conn *websocket.Conn, message any) {
	t.Helper()
	if err := conn.WriteJSON(message); err != nil {
		t.Errorf("server write: %v", err)
	}
}

// waitClosed blocks until the client closes the socket.
func waitClosed(conn *websocket.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

func testHello() Hello {
	return Hello{ClientType: "aries", ClientVersion: "test", InstanceID: "aries_sim_1", Locale: "en-US"}
}

func dialTest(t *testing.T, url string, hello Hello) (*Client, Ready) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, ready, err := Dial(ctx, url, []byte(testToken), hello)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close(context.Background()) })
	return client, ready
}

func nextEvent(t *testing.T, client *Client) Event {
	t.Helper()
	select {
	case event, ok := <-client.Events():
		if !ok {
			t.Fatalf("events closed: %v", client.Err())
		}
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for event")
	}
	return Event{}
}

func waitEventsClosed(t *testing.T, client *Client) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-client.Events():
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("events channel did not close")
		}
	}
}

func TestDialNegotiatesSessionWithBearerToken(t *testing.T) {
	hellos := make(chan map[string]any, 1)
	unexpected := make(chan map[string]any, 1)
	handlerDone := make(chan struct{})
	url := fakeGateway(t, func(conn *websocket.Conn, r *http.Request) {
		defer close(handlerDone)
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("authorization header %q", got)
		}
		// The server does not support permissions.respond.
		hello := acceptHello(t, conn, []string{"input.audio", "input.text", "playback.receipts", "tasks.commands", "session.heartbeat", "session.takeover"})
		hellos <- hello
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var message map[string]any
		if conn.ReadJSON(&message) == nil {
			unexpected <- message
		}
	})
	hello := testHello()
	hello.Connection = &Connection{VoiceEnabled: true, InputEnabled: true, OutputEnabled: true, Takeover: true}
	client, ready := dialTest(t, url, hello)

	sent := <-hellos
	if sent["type"] != "session.hello" || sent["event_id"] == "" {
		t.Fatalf("hello envelope %v", sent)
	}
	protocol, _ := sent["protocol"].(map[string]any)
	if protocol["min"] != "7.0.0" || protocol["max"] != "7.0.0" {
		t.Fatalf("protocol %v", protocol)
	}
	identity, _ := sent["client"].(map[string]any)
	if identity["type"] != "aries" || identity["version"] != "test" || identity["instance_id"] != "aries_sim_1" {
		t.Fatalf("client %v", identity)
	}
	connection, _ := sent["connection"].(map[string]any)
	if connection["voice_enabled"] != true || connection["output_enabled"] != true || connection["text_only"] != false || connection["takeover"] != true {
		t.Fatalf("connection %v", connection)
	}
	wantRequested := append(DefaultCapabilities(), CapabilitySessionTakeover)
	if fmt.Sprint(sent["capabilities"]) != fmt.Sprint(wantRequested) {
		t.Fatalf("requested %v, want %v", sent["capabilities"], wantRequested)
	}

	want := []string{"input.audio", "input.text", "playback.receipts", "tasks.commands", "session.heartbeat", "session.takeover"}
	if ready.ProtocolVersion != "7.0.0" || ready.SessionID != "main" || ready.LeaseGeneration != 3 || ready.Replaced ||
		fmt.Sprint(ready.Capabilities) != fmt.Sprint(want) {
		t.Fatalf("ready %#v", ready)
	}
	if !ready.Supports(CapabilityTaskCommands) || ready.Supports(CapabilityPermissionRespond) {
		t.Fatal("capability intersection not honoured")
	}
	// An unnegotiated command fails locally and never reaches the Gateway.
	if _, err := client.RespondPermission(context.Background(), "perm_1", PermissionTask); err == nil || !strings.Contains(err.Error(), "permissions.respond") {
		t.Fatalf("unnegotiated command error %v", err)
	}
	if err := client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Wait until the Gateway's read loop has seen the close, so a frame the
	// command wrongly sent would already be in unexpected.
	select {
	case <-handlerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("fake gateway did not finish reading")
	}
	select {
	case message := <-unexpected:
		t.Fatalf("gateway received %v", message)
	default:
	}
}

func TestDialSurfacesHandshakeErrors(t *testing.T) {
	cases := map[string]struct {
		reply     func(hello map[string]any) map[string]any
		closeCode int
		wantCode  string
	}{
		"version": {
			reply: func(hello map[string]any) map[string]any {
				return map[string]any{"type": "error", "event_id": "evt_g", "request_event_id": hello["event_id"],
					"error": map[string]any{"code": "protocol_version_unsupported", "message": "Gateway supports 7.0.0"}}
			},
			closeCode: websocket.CloseProtocolError, wantCode: "protocol_version_unsupported",
		},
		"occupied": {
			reply: func(map[string]any) map[string]any {
				return map[string]any{"type": "error", "event_id": "evt_g", "message": "busy",
					"error": map[string]any{"code": "client_occupied", "message": "Gateway already has an active Client connection"}}
			},
			closeCode: CloseOccupied, wantCode: "client_occupied",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
				hello := readJSON(t, conn)
				writeJSON(t, conn, tc.reply(hello))
				_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(tc.closeCode, tc.wantCode))
				waitClosed(conn)
			})
			_, _, err := Dial(context.Background(), url, nil, testHello())
			var protocolErr *ProtocolError
			if !errors.As(err, &protocolErr) || protocolErr.Code != tc.wantCode {
				t.Fatalf("dial error %v", err)
			}
		})
	}
}

func TestDialRejectedUpgradeDoesNotLeakToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "identity required "+r.Header.Get("Authorization"), http.StatusUnauthorized)
	}))
	defer server.Close()
	_, _, err := Dial(context.Background(), "ws"+strings.TrimPrefix(server.URL, "http")+RealtimePath, []byte(testToken), testHello())
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), testToken) {
		t.Fatalf("dial error %v", err)
	}
	if _, _, err := Dial(context.Background(), "ws://127.0.0.1:1"+RealtimePath, []byte("bad token\r\n"), testHello()); err == nil || strings.Contains(err.Error(), "bad token") {
		t.Fatalf("credential validation error %v", err)
	}
}

func TestSessionPingIsAnsweredWithCorrelatedPong(t *testing.T) {
	pongs := make(chan map[string]any, 1)
	url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
		acceptHello(t, conn, allCapabilities)
		writeJSON(t, conn, map[string]any{"type": "session.ping", "event_id": "evt_ping_7"})
		pongs <- readJSON(t, conn)
		writeJSON(t, conn, map[string]any{"type": "voice.state", "event_id": "evt_state", "state": "idle"})
		waitClosed(conn)
	})
	client, _ := dialTest(t, url, testHello())
	pong := <-pongs
	if pong["type"] != "session.pong" || pong["request_event_id"] != "evt_ping_7" || pong["event_id"] == "" || pong["event_id"] == nil {
		t.Fatalf("pong %v", pong)
	}
	if event := nextEvent(t, client); event.Type != EventVoiceState {
		t.Fatalf("ping leaked into events as %s", event.Type)
	}
}

func TestInputMessagesUseWireEncoding(t *testing.T) {
	received := make(chan map[string]any, 6)
	url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
		acceptHello(t, conn, allCapabilities)
		for range 5 {
			received <- readJSON(t, conn)
		}
		waitClosed(conn)
	})
	client, _ := dialTest(t, url, testHello())
	ctx := context.Background()
	pcm := []byte{0x01, 0x00, 0xff, 0x7f}
	if err := client.AppendAudio(ctx, pcm[:3]); err == nil {
		t.Fatal("odd-length PCM16 accepted")
	}
	if err := client.AppendAudio(ctx, pcm); err != nil {
		t.Fatal(err)
	}
	if err := client.SendText(ctx, "hello there"); err != nil {
		t.Fatal(err)
	}
	if err := client.PlaybackStarted(ctx, "resp_1"); err != nil {
		t.Fatal(err)
	}
	if err := client.PlaybackEnded(ctx, "resp_1"); err != nil {
		t.Fatal(err)
	}
	if err := client.PlaybackCancelled(ctx, "resp_2", "user_interruption"); err != nil {
		t.Fatal(err)
	}

	audio := <-received
	if audio["type"] != "input_audio_buffer.append" || audio["audio"] != base64.StdEncoding.EncodeToString(pcm) || audio["event_id"] == "" {
		t.Fatalf("audio %v", audio)
	}
	text := <-received
	parts, _ := text["parts"].([]any)
	if text["type"] != "conversation.item.create" || len(parts) != 1 || fmt.Sprint(parts[0]) != "map[text:hello there type:text]" {
		t.Fatalf("text %v", text)
	}
	for _, want := range []string{"playback.started:resp_1:", "playback.ended:resp_1:", "playback.cancelled:resp_2:user_interruption"} {
		receipt := <-received
		reason, _ := receipt["reason"].(string)
		if got := fmt.Sprintf("%v:%v:%s", receipt["type"], receipt["responseId"], reason); got != want || receipt["event_id"] == "" {
			t.Fatalf("receipt %v, want %s", receipt, want)
		}
	}
}

func TestTaskCommandsCorrelateResultsAndErrors(t *testing.T) {
	requests := make(chan map[string]any, 2)
	url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
		acceptHello(t, conn, allCapabilities)
		create := readJSON(t, conn)
		requests <- create
		// An unrelated push and a foreign result arrive before the matching result.
		writeJSON(t, conn, map[string]any{"type": "task.accepted", "event_id": "evt_push", "sequence": 1,
			"task": map[string]any{"id": "task_9", "workState": "submitted", "status": "queued"}})
		writeJSON(t, conn, map[string]any{"type": "error", "event_id": "evt_other", "request_event_id": "evt_client_other",
			"error": map[string]any{"code": "internal", "message": "other"}})
		writeJSON(t, conn, map[string]any{"type": "task.create.result", "event_id": "evt_result", "request_event_id": create["event_id"],
			"task": map[string]any{"id": "task_42", "workState": "submitted", "status": "queued", "objective": "check disk", "result": nil}})
		get := readJSON(t, conn)
		requests <- get
		writeJSON(t, conn, map[string]any{"type": "error", "event_id": "evt_err", "request_event_id": get["event_id"],
			"error": map[string]any{"code": "task_not_found", "message": "task not found"}})
		waitClosed(conn)
	})
	client, _ := dialTest(t, url, testHello())
	task, err := client.CreateTask(context.Background(), "check disk")
	if err != nil {
		t.Fatal(err)
	}
	if task.ID != "task_42" || task.Objective != "check disk" || task.Terminal() || !strings.Contains(string(task.Raw), `"objective":"check disk"`) {
		t.Fatalf("task %#v", task)
	}
	create := <-requests
	message, _ := create["message"].(map[string]any)
	if create["type"] != "task.create" || fmt.Sprint(message["parts"]) != "[map[text:check disk type:text]]" {
		t.Fatalf("task.create %v", create)
	}

	_, err = client.GetTask(context.Background(), "task_missing")
	var protocolErr *ProtocolError
	if !errors.As(err, &protocolErr) || protocolErr.Code != "task_not_found" {
		t.Fatalf("get error %v", err)
	}
	if get := <-requests; get["type"] != "task.get" || get["task_id"] != "task_missing" {
		t.Fatalf("task.get %v", get)
	}
	if push := nextEvent(t, client); push.Type != EventTaskAccepted || push.Sequence != 1 {
		t.Fatalf("push %#v", push)
	}
	if foreign := nextEvent(t, client); foreign.Type != EventError || foreign.RequestEventID != "evt_client_other" {
		t.Fatalf("foreign result %#v", foreign)
	}
}

func TestEventsDecodeWithReceiveTimes(t *testing.T) {
	pcm := []byte{0x10, 0x00, 0x20, 0x00}
	pushes := []map[string]any{
		{"type": "voice.ready", "event_id": "e1", "inputSampleRate": 16000, "provider": "dashscope"},
		{"type": "response.started", "event_id": "e2", "responseId": "resp_1", "turnId": "turn_1"},
		{"type": "audio.delta", "event_id": "e3", "audio": base64.StdEncoding.EncodeToString(pcm), "sampleRate": 24000, "responseId": "resp_1", "turnId": "turn_1"},
		{"type": "transcript.delta", "event_id": "e4", "role": "assistant", "content": "Hel", "responseId": "resp_1"},
		{"type": "transcript.final", "event_id": "e5", "role": "assistant", "content": "Hello", "responseId": "resp_1"},
		{"type": "tool.call", "event_id": "e6", "callId": "call_1", "name": "spawn_thinking", "surface": "backend", "status": "received",
			"arguments": map[string]any{"objective": "find the largest file"}},
		{"type": "task.completed", "event_id": "e7", "sequence": 4, "task": map[string]any{"id": "task_1", "workState": "completed",
			"status": "completed", "objective": "find the largest file", "result": "It is /var/log/big.log", "createdAt": 1787803060177}},
		{"type": "task.input.requested", "event_id": "e8", "sequence": 5, "task": map[string]any{"id": "task_2", "workState": "input_required", "status": "running"},
			"input": map[string]any{"id": "input_1", "taskId": "task_2", "status": "pending", "kind": "input", "mode": "text", "prompt": "Which disk?"}},
		{"type": "error", "event_id": "e9", "message": "realtime provider unavailable"},
	}
	url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
		acceptHello(t, conn, allCapabilities)
		for _, push := range pushes {
			writeJSON(t, conn, push)
		}
		waitClosed(conn)
	})
	before := time.Now()
	client, _ := dialTest(t, url, testHello())
	events := make([]Event, len(pushes))
	for i := range events {
		events[i] = nextEvent(t, client)
	}
	after := time.Now()
	for i, event := range events {
		if event.Type != pushes[i]["type"] || event.EventID != pushes[i]["event_id"] || len(event.Raw) == 0 {
			t.Fatalf("event %d %#v", i, event)
		}
		if event.ReceivedAt.Before(before) || event.ReceivedAt.After(after) || (i > 0 && event.ReceivedAt.Before(events[i-1].ReceivedAt)) {
			t.Fatalf("event %d receive time %v outside [%v, %v]", i, event.ReceivedAt, before, after)
		}
	}

	voice, err := events[0].VoiceReady()
	if err != nil || voice.InputSampleRate != 16000 || client.InputSampleRate() != 16000 {
		t.Fatalf("voice.ready %#v %v rate %d", voice, err, client.InputSampleRate())
	}
	if response, err := events[1].Response(); err != nil || response.ResponseID != "resp_1" || response.TurnID != "turn_1" {
		t.Fatalf("response %#v %v", response, err)
	}
	audio, err := events[2].AudioDelta()
	if err != nil || audio.SampleRate != 24000 || string(audio.PCM) != string(pcm) || audio.ResponseID != "resp_1" {
		t.Fatalf("audio %#v %v", audio, err)
	}
	if _, err := events[2].Transcript(); err == nil {
		t.Fatal("audio.delta decoded as transcript")
	}
	delta, _ := events[3].Transcript()
	final, _ := events[4].Transcript()
	if delta.Final || delta.Content != "Hel" || !final.Final || final.Content != "Hello" || final.Role != "assistant" {
		t.Fatalf("transcripts %#v %#v", delta, final)
	}
	call, err := events[5].ToolCall()
	objective, delegated := call.Delegation()
	if err != nil || !delegated || objective != "find the largest file" || call.Status != "received" {
		t.Fatalf("tool call %#v %v", call, err)
	}
	completed, err := events[6].TaskEvent()
	if err != nil || completed.Task.ID != "task_1" || !completed.Task.Terminal() || completed.Task.Result != "It is /var/log/big.log" ||
		completed.Task.CreatedAt != 1787803060177 || events[6].Sequence != 4 {
		t.Fatalf("task.completed %#v %v", completed, err)
	}
	input, err := events[7].TaskEvent()
	if err != nil || input.Input == nil || input.Input.ID != "input_1" || input.Input.Prompt != "Which disk?" || input.Task.WorkState != "input_required" {
		t.Fatalf("task.input.requested %#v %v", input, err)
	}
	protocolErr, err := events[8].ProtocolError()
	if err != nil || protocolErr.Code != "" || protocolErr.Message != "realtime provider unavailable" {
		t.Fatalf("error %#v %v", protocolErr, err)
	}
}

func TestCloseIsIdempotentAndClosesEvents(t *testing.T) {
	url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
		acceptHello(t, conn, allCapabilities)
		waitClosed(conn)
	})
	client, _ := dialTest(t, url, testHello())
	for range 2 {
		if err := client.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	waitEventsClosed(t, client)
	if client.Err() != nil {
		t.Fatalf("local close reported %v", client.Err())
	}
	if err := client.SendText(context.Background(), "late"); !errors.Is(err, ErrClosed) {
		t.Fatalf("send after close %v", err)
	}
	if _, err := client.GetTask(context.Background(), "task_1"); !errors.Is(err, ErrClosed) {
		t.Fatalf("request after close %v", err)
	}
}

func TestReaderStopsWhenGatewayClosesSession(t *testing.T) {
	requested := make(chan struct{})
	url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
		acceptHello(t, conn, allCapabilities)
		readJSON(t, conn)
		close(requested)
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(CloseReplaced, "client_replaced"))
	})
	client, _ := dialTest(t, url, testHello())
	_, err := client.CreateTask(context.Background(), "never answered")
	<-requested
	var closed *ClosedError
	if !errors.As(err, &closed) || closed.Code != CloseReplaced {
		t.Fatalf("pending command error %v", err)
	}
	waitEventsClosed(t, client)
	if !errors.As(client.Err(), &closed) || closed.Code != CloseReplaced {
		t.Fatalf("reader error %v", client.Err())
	}
	if err := client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestContextCancellation(t *testing.T) {
	t.Run("handshake", func(t *testing.T) {
		url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
			readJSON(t, conn) // never answers session.hello
			waitClosed(conn)
		})
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		if _, _, err := Dial(ctx, url, nil, testHello()); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("dial error %v", err)
		}
		if time.Since(start) > 3*time.Second {
			t.Fatal("dial ignored its deadline")
		}
	})
	t.Run("command wait keeps session", func(t *testing.T) {
		texts := make(chan map[string]any, 1)
		received := make(chan struct{})
		url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
			acceptHello(t, conn, allCapabilities)
			readJSON(t, conn) // task.get is never answered
			close(received)
			texts <- readJSON(t, conn)
			waitClosed(conn)
		})
		client, _ := dialTest(t, url, testHello())
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			// Cancel while GetTask waits for the reply: the server has read
			// task.get, and holding the write slot means send has finished
			// with it, so the cancellation cannot close the socket mid-write.
			<-received
			client.writeSlot <- struct{}{}
			cancel()
			<-client.writeSlot
		}()
		if _, err := client.GetTask(ctx, "task_1"); !errors.Is(err, context.Canceled) {
			t.Fatalf("get error %v", err)
		}
		if err := client.SendText(context.Background(), "still here"); err != nil {
			t.Fatal(err)
		}
		if text := <-texts; text["type"] != "conversation.item.create" {
			t.Fatalf("after cancellation %v", text)
		}
	})
	t.Run("cancelled before send", func(t *testing.T) {
		url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
			acceptHello(t, conn, allCapabilities)
			waitClosed(conn)
		})
		client, _ := dialTest(t, url, testHello())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := client.AppendAudio(ctx, []byte{0, 0}); !errors.Is(err, context.Canceled) {
			t.Fatalf("append error %v", err)
		}
		if client.Err() != nil {
			t.Fatalf("session ended: %v", client.Err())
		}
	})
}

func TestHealth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" || r.Header.Get("Authorization") != "Bearer "+testToken {
			http.Error(w, "identity required", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "status": "ready", "protocolVersion": "5.10.0", "capabilities": []string{"realtime.conversation-client-v1"},
			"voiceConfigured": true, "realtimeProvider": "dashscope", "realtimeInputSampleRate": 16000, "backend": map[string]any{"ok": true},
		})
	}))
	defer server.Close()
	status, err := Health(context.Background(), server.URL, []byte(testToken))
	if err != nil {
		t.Fatal(err)
	}
	if !status.OK || status.ProtocolVersion != "5.10.0" || !status.VoiceConfigured || status.RealtimeInputSampleRate != 16000 ||
		status.RealtimeProvider != "dashscope" || !strings.Contains(string(status.Raw), `"backend"`) {
		t.Fatalf("health %#v", status)
	}
	if _, err := Health(context.Background(), server.URL, []byte("wrong")); err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("unauthorized health error %v", err)
	}
}

// cancelledAfterFirstCheck is cancelled from the start, but its first Err call
// reports nil: send passes its entry check and then finds the write slot and
// Done ready together, the race a cancellation during the slot wait creates.
type cancelledAfterFirstCheck struct {
	context.Context
	done  chan struct{}
	calls atomic.Int32
}

func (c *cancelledAfterFirstCheck) Done() <-chan struct{} { return c.done }

func (c *cancelledAfterFirstCheck) Err() error {
	if c.calls.Add(1) == 1 {
		return nil
	}
	return context.Canceled
}

func TestCancelledSendNeitherWritesNorClosesAfterAcquiringSlot(t *testing.T) {
	texts := make(chan map[string]any, 1)
	url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
		acceptHello(t, conn, allCapabilities)
		texts <- readJSON(t, conn)
		waitClosed(conn)
	})
	client, _ := dialTest(t, url, testHello())
	for range 64 {
		done := make(chan struct{})
		close(done)
		ctx := &cancelledAfterFirstCheck{Context: context.Background(), done: done}
		if err := client.SendText(ctx, "cancelled"); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled send error %v", err)
		}
	}
	if err := client.Err(); err != nil {
		t.Fatalf("cancelled sends ended the session: %v", err)
	}
	if err := client.SendText(context.Background(), "kept"); err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprint(<-texts); !strings.Contains(text, "kept") || strings.Contains(text, "cancelled") {
		t.Fatalf("first frame the gateway received %s", text)
	}
}

func TestErrIsVisibleAsSoonAsEventsClose(t *testing.T) {
	for range 20 {
		url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
			acceptHello(t, conn, allCapabilities)
			_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(CloseReplaced, "client_replaced"))
			waitClosed(conn)
		})
		client, _ := dialTest(t, url, testHello())
		timeout := time.After(5 * time.Second)
	drain:
		for {
			select {
			case _, ok := <-client.Events():
				if !ok {
					break drain
				}
			case <-timeout:
				t.Fatal("events channel did not close")
			}
		}
		var closed *ClosedError
		if err := client.Err(); !errors.As(err, &closed) || closed.Code != CloseReplaced {
			t.Fatalf("Err right after Events closed: %v", err)
		}
	}
}

func TestUnavailableVoiceConnectionForgetsTheInputRate(t *testing.T) {
	url := fakeGateway(t, func(conn *websocket.Conn, _ *http.Request) {
		acceptHello(t, conn, allCapabilities)
		writeJSON(t, conn, map[string]any{"type": "voice.ready", "event_id": "e1", "inputSampleRate": 24000})
		writeJSON(t, conn, map[string]any{"type": "voice.connection", "event_id": "e2", "state": "unavailable", "provider": "openai"})
		waitClosed(conn)
	})
	client, _ := dialTest(t, url, testHello())
	if event := nextEvent(t, client); event.Type != EventVoiceReady {
		t.Fatalf("first event %s", event.Type)
	}
	// The reader records the rate before it delivers each event.
	event := nextEvent(t, client)
	if connection, err := event.VoiceConnection(); err != nil || connection.State != "unavailable" || client.InputSampleRate() != 0 {
		t.Fatalf("connection %#v %v, rate %d after unavailable", connection, err, client.InputSampleRate())
	}
}
