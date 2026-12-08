// Package gateway implements a native client for qwen-audio-agent's Gateway
// Client Protocol (GCP) 7.0: one WebSocket per session to /api/realtime.
//
// The wire vocabulary follows the qwen-audio-agent implementation (v2.2.0),
// which is authoritative where docs/gateway-protocol.md differs. In particular
// the Gateway pushes audio.delta, transcript.delta/final and response.started,
// not the OpenAI-style response.output_audio.* names listed in that document.
package gateway

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// ProtocolVersion is the only GCP wire version this client speaks.
	ProtocolVersion = "7.0.0"
	// RealtimePath is the Gateway's WebSocket endpoint path.
	RealtimePath = "/api/realtime"

	maxMessageBytes = 16 << 20
	eventQueueSize  = 4096
	controlTimeout  = 5 * time.Second
)

// Capabilities used by this client. Ready.Capabilities holds the negotiated set.
const (
	CapabilityInputAudio        = "input.audio"
	CapabilityInputText         = "input.text"
	CapabilityPlaybackReceipts  = "playback.receipts"
	CapabilityTaskCommands      = "tasks.commands"
	CapabilityPermissionRespond = "permissions.respond"
	CapabilityInputRespond      = "tasks.input.respond"
	CapabilitySessionHeartbeat  = "session.heartbeat"
	CapabilitySessionTakeover   = "session.takeover"
)

// Close codes the Gateway uses when it ends a Client lease.
const (
	CloseReplaced = 4001
	CloseOccupied = 4002
	CloseRevoked  = 4003
)

// ErrClosed reports an operation on a client closed by Close.
var ErrClosed = errors.New("qwen-audio gateway client closed")

// ClosedError reports that the Gateway or the network ended the session.
// Code is the WebSocket close code, or 0 when the connection was lost without one.
type ClosedError struct {
	Code int
}

func (e *ClosedError) Error() string {
	switch e.Code {
	case 0:
		return "qwen-audio gateway connection lost"
	case CloseReplaced:
		return "qwen-audio gateway closed the session: client replaced"
	case CloseOccupied:
		return "qwen-audio gateway closed the session: client occupied"
	case CloseRevoked:
		return "qwen-audio gateway closed the session: credential revoked"
	default:
		return fmt.Sprintf("qwen-audio gateway closed the session (code %d)", e.Code)
	}
}

// DefaultCapabilities returns the capabilities this client implements.
func DefaultCapabilities() []string {
	return []string{
		CapabilityInputAudio,
		CapabilityInputText,
		CapabilityPlaybackReceipts,
		CapabilityTaskCommands,
		CapabilityPermissionRespond,
		CapabilityInputRespond,
		CapabilitySessionHeartbeat,
	}
}

// Hello is the client part of session.hello.
type Hello struct {
	ClientType    string // required, at most 40 characters
	ClientVersion string
	InstanceID    string // required, at most 128 characters
	Label         string
	// Capabilities requested from the Gateway; nil means DefaultCapabilities.
	Capabilities []string
	Locale       string
	TimeZone     string
	// Connection is sent verbatim when set. When nil the Gateway derives the
	// voice/input/output mode from the input.audio capability.
	Connection *Connection
}

// Connection is session.hello's connection block.
type Connection struct {
	VoiceEnabled  bool   `json:"voice_enabled"`
	InputEnabled  bool   `json:"input_enabled"`
	OutputEnabled bool   `json:"output_enabled"`
	TextOnly      bool   `json:"text_only"`
	Provider      string `json:"provider,omitempty"`
	OutputVoice   string `json:"output_voice,omitempty"`
	// Takeover replaces the owner's active Client; it adds session.takeover.
	Takeover bool `json:"takeover,omitempty"`
}

// Ready is the negotiated session.ready result. The input audio sample rate is
// not part of it: the Gateway reports it later in voice.ready (see
// Event.VoiceReady and Client.InputSampleRate).
type Ready struct {
	ProtocolVersion string
	SessionID       string
	Capabilities    []string
	LeaseGeneration int64
	Replaced        bool
}

// Supports reports whether capability was negotiated.
func (r Ready) Supports(capability string) bool {
	for _, value := range r.Capabilities {
		if value == capability {
			return true
		}
	}
	return false
}

// Client is one GCP session. Its methods are safe for concurrent use.
type Client struct {
	conn  *websocket.Conn
	ready Ready

	writeSlot  chan struct{}
	events     chan Event
	closing    chan struct{}
	readerDone chan struct{}
	closeOnce  sync.Once

	mu         sync.Mutex
	pending    map[string]chan reply
	helloID    string
	handshaken bool
	readErr    error
	inputRate  int
}

type reply struct {
	envelope envelope
	raw      json.RawMessage
	err      error
}

type envelope struct {
	Type           string `json:"type"`
	EventID        string `json:"event_id"`
	RequestEventID string `json:"request_event_id"`
	Sequence       int64  `json:"sequence"`
}

// Dial opens one Gateway session at rawURL (ws:// or wss://, normally
// ending in /api/realtime, optionally with ?sessionId=). A non-empty token is
// sent only as the handshake's Authorization: Bearer header and is not retained.
// Dial returns after the correlated session.ready.
func Dial(ctx context.Context, rawURL string, token []byte, hello Hello) (*Client, Ready, error) {
	id := newEventID()
	message, capabilities, err := helloMessage(id, hello)
	if err != nil {
		return nil, Ready{}, err
	}
	header := http.Header{}
	if len(token) > 0 {
		if !validToken(token) {
			return nil, Ready{}, errors.New("invalid qwen-audio gateway credential")
		}
		header.Set("Authorization", "Bearer "+string(token))
	}
	conn, err := dialWebSocket(ctx, rawURL, header)
	if err != nil {
		return nil, Ready{}, err
	}
	conn.SetReadLimit(maxMessageBytes)
	client := &Client{
		conn:       conn,
		writeSlot:  make(chan struct{}, 1),
		events:     make(chan Event, eventQueueSize),
		closing:    make(chan struct{}),
		readerDone: make(chan struct{}),
		pending:    map[string]chan reply{},
		helloID:    id,
	}
	result := make(chan reply, 1)
	client.pending[id] = result
	go client.read()

	fail := func(err error) (*Client, Ready, error) {
		closeCtx, cancel := context.WithTimeout(context.Background(), controlTimeout)
		defer cancel()
		_ = client.Close(closeCtx)
		return nil, Ready{}, err
	}
	if err := client.send(ctx, message); err != nil {
		return fail(err)
	}
	var answer reply
	select {
	case answer = <-result:
	case <-ctx.Done():
		return fail(ctx.Err())
	}
	if answer.err != nil {
		return fail(answer.err)
	}
	if answer.envelope.Type == "error" {
		return fail(decodeProtocolError(answer.raw))
	}
	ready, err := decodeReady(answer.raw, capabilities)
	if err != nil {
		return fail(err)
	}
	client.ready = ready
	// The caller's copy must not alias the capabilities require checks.
	ready.Capabilities = slices.Clone(ready.Capabilities)
	return client, ready, nil
}

func helloMessage(id string, hello Hello) (map[string]any, []string, error) {
	clientType := strings.TrimSpace(hello.ClientType)
	instanceID := strings.TrimSpace(hello.InstanceID)
	if clientType == "" || len(clientType) > 40 {
		return nil, nil, errors.New("qwen-audio gateway client type must have 1-40 characters")
	}
	if instanceID == "" || len(instanceID) > 128 {
		return nil, nil, errors.New("qwen-audio gateway client instance ID must have 1-128 characters")
	}
	requested := hello.Capabilities
	if requested == nil {
		requested = DefaultCapabilities()
	}
	capabilities := []string{}
	seen := map[string]bool{}
	add := func(capability string) {
		if !seen[capability] {
			seen[capability] = true
			capabilities = append(capabilities, capability)
		}
	}
	for _, capability := range requested {
		add(capability)
	}
	if hello.Connection != nil && hello.Connection.Takeover {
		add(CapabilitySessionTakeover)
	}
	client := map[string]any{"type": clientType, "instance_id": instanceID}
	if hello.ClientVersion != "" {
		client["version"] = hello.ClientVersion
	}
	if hello.Label != "" {
		client["label"] = hello.Label
	}
	message := map[string]any{
		"type":         "session.hello",
		"event_id":     id,
		"protocol":     map[string]string{"min": ProtocolVersion, "max": ProtocolVersion},
		"client":       client,
		"capabilities": capabilities,
	}
	if hello.Locale != "" {
		message["locale"] = hello.Locale
	}
	if hello.TimeZone != "" {
		message["time_zone"] = hello.TimeZone
	}
	if hello.Connection != nil {
		message["connection"] = hello.Connection
	}
	return message, capabilities, nil
}

func decodeReady(raw json.RawMessage, requested []string) (Ready, error) {
	var wire struct {
		Type            string   `json:"type"`
		ProtocolVersion string   `json:"protocol_version"`
		SessionID       string   `json:"session_id"`
		Capabilities    []string `json:"capabilities"`
		Connection      *struct {
			LeaseGeneration int64 `json:"lease_generation"`
			Replaced        bool  `json:"replaced"`
		} `json:"connection"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || wire.Type != "session.ready" {
		return Ready{}, errors.New("invalid qwen-audio gateway session.ready")
	}
	if wire.ProtocolVersion != ProtocolVersion {
		return Ready{}, fmt.Errorf("qwen-audio gateway selected unsupported protocol %q", bounded(wire.ProtocolVersion))
	}
	if wire.SessionID == "" {
		return Ready{}, errors.New("qwen-audio gateway session.ready has no session ID")
	}
	allowed := map[string]bool{}
	for _, capability := range requested {
		allowed[capability] = true
	}
	for _, capability := range wire.Capabilities {
		if !allowed[capability] {
			return Ready{}, fmt.Errorf("qwen-audio gateway negotiated unrequested capability %q", bounded(capability))
		}
	}
	ready := Ready{
		ProtocolVersion: wire.ProtocolVersion,
		SessionID:       wire.SessionID,
		Capabilities:    append([]string{}, wire.Capabilities...),
	}
	if wire.Connection != nil {
		ready.LeaseGeneration = wire.Connection.LeaseGeneration
		ready.Replaced = wire.Connection.Replaced
	}
	return ready, nil
}

func dialWebSocket(ctx context.Context, rawURL string, header http.Header) (*websocket.Conn, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "ws" && parsed.Scheme != "wss") || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("invalid qwen-audio gateway WebSocket URL")
	}
	// DialContext bounds connection establishment; closing the socket also
	// interrupts an HTTP upgrade when cancellation has no deadline. The zero
	// Dialer uses no proxy, so the credential never traverses a host proxy.
	stop := func() bool { return true }
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err == nil {
			stop = context.AfterFunc(ctx, func() { _ = conn.Close() })
		}
		return conn, err
	}}
	conn, response, err := dialer.DialContext(ctx, rawURL, header)
	stop()
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if ctx.Err() != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, ctx.Err()
	}
	if err != nil {
		// Never render the library error or response: either may echo the URL or headers.
		if response != nil {
			return nil, fmt.Errorf("qwen-audio gateway WebSocket handshake failed (HTTP %d)", response.StatusCode)
		}
		return nil, errors.New("qwen-audio gateway WebSocket handshake failed")
	}
	return conn, nil
}

func validToken(token []byte) bool {
	for _, b := range token {
		if b <= ' ' || b == 0x7f {
			return false
		}
	}
	return true
}

// Events returns every uncorrelated server push in arrival order. Correlated
// command results are returned by their methods instead, and session.ping is
// answered internally. The channel closes after the reader stops. The reader
// blocks while the buffer is full, so consumers must drain it.
func (c *Client) Events() <-chan Event {
	return c.events
}

// Err returns why the reader stopped: nil while running or after Close,
// otherwise a *ClosedError or a protocol error. The cause is published before
// Events closes, so a consumer that sees Events close can read it at once.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.readErr
}

// InputSampleRate returns the input sample rate from the latest voice.ready,
// or 0 before the Gateway has reported one. It can change when the Gateway
// rebuilds its realtime session.
func (c *Client) InputSampleRate() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inputRate
}

// Close sends a normal close frame, closes the socket, and waits for the reader
// to stop and the events channel to close. It is safe to call more than once.
func (c *Client) Close(ctx context.Context) error {
	c.closeOnce.Do(func() {
		close(c.closing)
		deadline := time.Now().Add(controlTimeout)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		_ = c.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), deadline)
		_ = c.conn.Close()
	})
	select {
	case <-c.readerDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// AppendAudio sends one input_audio_buffer.append chunk: little-endian PCM16
// mono at InputSampleRate, base64 encoded.
func (c *Client) AppendAudio(ctx context.Context, pcm16 []byte) error {
	if err := c.require(CapabilityInputAudio); err != nil {
		return err
	}
	if len(pcm16) == 0 || len(pcm16)%2 != 0 {
		return errors.New("PCM16 audio chunk must be a non-empty, even number of bytes")
	}
	return c.send(ctx, map[string]any{
		"type":     "input_audio_buffer.append",
		"event_id": newEventID(),
		"audio":    base64.StdEncoding.EncodeToString(pcm16),
	})
}

// SendText submits one typed user turn as conversation.item.create.
func (c *Client) SendText(ctx context.Context, text string) error {
	if err := c.require(CapabilityInputText); err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("qwen-audio gateway text input is empty")
	}
	return c.send(ctx, map[string]any{
		"type":     "conversation.item.create",
		"event_id": newEventID(),
		"parts":    []any{textPart(text)},
	})
}

// PlaybackStarted reports that audio for responseID became audible. With
// playback.receipts negotiated the Gateway holds assistant transcripts and
// spoken Task notifications until this receipt.
func (c *Client) PlaybackStarted(ctx context.Context, responseID string) error {
	return c.playback(ctx, "playback.started", responseID, "")
}

// PlaybackEnded reports that audio for responseID finished playing.
func (c *Client) PlaybackEnded(ctx context.Context, responseID string) error {
	return c.playback(ctx, "playback.ended", responseID, "")
}

// PlaybackCancelled reports that audio for responseID was discarded or cut off.
func (c *Client) PlaybackCancelled(ctx context.Context, responseID, reason string) error {
	return c.playback(ctx, "playback.cancelled", responseID, reason)
}

func (c *Client) playback(ctx context.Context, typ, responseID, reason string) error {
	if err := c.require(CapabilityPlaybackReceipts); err != nil {
		return err
	}
	if responseID == "" {
		return errors.New("qwen-audio gateway playback receipt requires a response ID")
	}
	message := map[string]any{"type": typ, "event_id": newEventID(), "responseId": responseID}
	if reason != "" {
		message["reason"] = reason
	}
	return c.send(ctx, message)
}

// CreateTask submits an explicit background Task with one text part. The
// snapshot is the immediate result; lifecycle changes arrive as task.* events.
func (c *Client) CreateTask(ctx context.Context, text string) (TaskSnapshot, error) {
	if strings.TrimSpace(text) == "" {
		return TaskSnapshot{}, errors.New("qwen-audio gateway Task text is empty")
	}
	raw, err := c.request(ctx, CapabilityTaskCommands, "task.create", map[string]any{
		"message": map[string]any{"parts": []any{textPart(text)}},
	})
	if err != nil {
		return TaskSnapshot{}, err
	}
	return decodeTaskResult(raw, "")
}

// GetTask reads one Task snapshot.
func (c *Client) GetTask(ctx context.Context, taskID string) (TaskSnapshot, error) {
	if taskID == "" {
		return TaskSnapshot{}, errors.New("qwen-audio gateway Task ID is required")
	}
	raw, err := c.request(ctx, CapabilityTaskCommands, "task.get", map[string]any{"task_id": taskID})
	if err != nil {
		return TaskSnapshot{}, err
	}
	return decodeTaskResult(raw, taskID)
}

// CancelTask requests cancellation and returns the snapshot at acceptance; the
// final state arrives as task.cancelled or task.failed.
func (c *Client) CancelTask(ctx context.Context, taskID string) (TaskSnapshot, error) {
	if taskID == "" {
		return TaskSnapshot{}, errors.New("qwen-audio gateway Task ID is required")
	}
	raw, err := c.request(ctx, CapabilityTaskCommands, "task.cancel", map[string]any{"task_id": taskID})
	if err != nil {
		return TaskSnapshot{}, err
	}
	return decodeTaskResult(raw, taskID)
}

// InputAction is a task.input.respond action.
type InputAction string

const (
	InputAccept  InputAction = "accept"
	InputDecline InputAction = "decline"
	InputCancel  InputAction = "cancel"
)

// RespondInput answers a pending backend input request (task.input.requested)
// and returns the Gateway's raw "input" result object.
func (c *Client) RespondInput(ctx context.Context, taskID, inputRequestID string, action InputAction, text string) (json.RawMessage, error) {
	switch action {
	case InputAccept, InputDecline, InputCancel:
	default:
		return nil, errors.New("invalid qwen-audio gateway input action")
	}
	if taskID == "" || inputRequestID == "" {
		return nil, errors.New("qwen-audio gateway Task and input request IDs are required")
	}
	payload := map[string]any{"task_id": taskID, "input_request_id": inputRequestID, "action": string(action)}
	if text != "" {
		payload["text"] = text
	}
	raw, err := c.request(ctx, CapabilityInputRespond, "task.input.respond", payload)
	if err != nil {
		return nil, err
	}
	return resultField(raw, "input")
}

// PermissionDecision is a permission.respond decision (wire 7.0).
type PermissionDecision string

const (
	// PermissionTask allows the current Task until it ends.
	PermissionTask PermissionDecision = "task"
	// PermissionAlways allows later requests across Tasks in this session.
	PermissionAlways PermissionDecision = "always"
	// PermissionReject rejects the current operation.
	PermissionReject PermissionDecision = "reject"
)

// RespondPermission resolves a pending authorization (task.permission.requested)
// and returns the Gateway's raw "permission" result object.
func (c *Client) RespondPermission(ctx context.Context, permissionID string, decision PermissionDecision) (json.RawMessage, error) {
	switch decision {
	case PermissionTask, PermissionAlways, PermissionReject:
	default:
		return nil, errors.New("invalid qwen-audio gateway permission decision")
	}
	if permissionID == "" {
		return nil, errors.New("qwen-audio gateway permission ID is required")
	}
	raw, err := c.request(ctx, CapabilityPermissionRespond, "permission.respond", map[string]any{
		"permission_id": permissionID,
		"decision":      string(decision),
	})
	if err != nil {
		return nil, err
	}
	return resultField(raw, "permission")
}

func textPart(text string) map[string]string {
	return map[string]string{"type": "text", "text": text}
}

func decodeTaskResult(raw json.RawMessage, wantID string) (TaskSnapshot, error) {
	var result struct {
		Task *TaskSnapshot `json:"task"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.Task == nil || result.Task.ID == "" {
		return TaskSnapshot{}, errors.New("invalid qwen-audio gateway Task result")
	}
	if wantID != "" && result.Task.ID != wantID {
		return TaskSnapshot{}, errors.New("qwen-audio gateway Task ID mismatch")
	}
	return *result.Task, nil
}

func resultField(raw json.RawMessage, field string) (json.RawMessage, error) {
	var result map[string]json.RawMessage
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, errors.New("invalid qwen-audio gateway command result")
	}
	return result[field], nil
}

func (c *Client) require(capability string) error {
	if !c.ready.Supports(capability) {
		return fmt.Errorf("qwen-audio gateway capability %s was not negotiated", capability)
	}
	return nil
}

// request sends one correlated command and waits for its result or error.
// Cancelling ctx while waiting abandons the result but keeps the session.
func (c *Client) request(ctx context.Context, capability, typ string, payload map[string]any) (json.RawMessage, error) {
	if err := c.require(capability); err != nil {
		return nil, err
	}
	id := newEventID()
	result := make(chan reply, 1)
	c.mu.Lock()
	if c.pending == nil {
		c.mu.Unlock()
		return nil, c.closedErr()
	}
	c.pending[id] = result
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.pending != nil {
			delete(c.pending, id)
		}
		c.mu.Unlock()
	}()
	payload["type"] = typ
	payload["event_id"] = id
	if err := c.send(ctx, payload); err != nil {
		return nil, err
	}
	select {
	case answer := <-result:
		if answer.err != nil {
			return nil, answer.err
		}
		if answer.envelope.Type == "error" {
			return nil, decodeProtocolError(answer.raw)
		}
		if answer.envelope.Type != typ+".result" {
			return nil, fmt.Errorf("unexpected qwen-audio gateway reply to %s", typ)
		}
		return answer.raw, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// send writes one JSON text frame. Cancelling ctx while the frame is being
// written closes the session, because a partial frame corrupts the stream.
func (c *Client) send(ctx context.Context, message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return errors.New("encode qwen-audio gateway message")
	}
	if len(data) > maxMessageBytes {
		return errors.New("qwen-audio gateway message exceeds size limit")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case c.writeSlot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closing:
		return c.closedErr()
	case <-c.readerDone:
		return c.closedErr()
	}
	defer func() { <-c.writeSlot }()
	// The slot and cancellation can become ready together; a cancelled
	// operation must not start a write or arm the socket-close callback.
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-c.closing:
		return c.closedErr()
	case <-c.readerDone:
		return c.closedErr()
	default:
	}
	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = c.conn.Close()
		close(closed)
	})
	err = c.conn.WriteMessage(websocket.TextMessage, data)
	if !stop() {
		// Cancellation is closing the socket: finish that before the next
		// write takes the slot, and report the write as cancelled.
		<-closed
		return ctx.Err()
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("write qwen-audio gateway message failed")
	}
	return nil
}

func (c *Client) closedErr() error {
	select {
	case <-c.closing:
		return ErrClosed
	default:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readErr != nil {
		return c.readErr
	}
	return ErrClosed
}

func (c *Client) read() {
	for {
		_, data, err := c.conn.ReadMessage()
		received := time.Now()
		if err != nil {
			c.finish(readError(err))
			return
		}
		var head envelope
		if json.Unmarshal(data, &head) != nil || head.Type == "" {
			c.finish(errors.New("qwen-audio gateway sent an invalid JSON event"))
			return
		}
		if head.Type == "session.ping" {
			c.pong(head.EventID)
			continue
		}
		if c.resolve(head, data) {
			continue
		}
		if head.Type == EventVoiceReady {
			var ready VoiceReady
			if json.Unmarshal(data, &ready) == nil && ready.InputSampleRate > 0 {
				c.mu.Lock()
				c.inputRate = ready.InputSampleRate
				c.mu.Unlock()
			}
		}
		if head.Type == EventVoiceConnection {
			// A rebuilt realtime session reports its rate in a new voice.ready.
			var connection VoiceConnection
			if json.Unmarshal(data, &connection) == nil && connection.State == "unavailable" {
				c.mu.Lock()
				c.inputRate = 0
				c.mu.Unlock()
			}
		}
		event := Event{
			Type:           head.Type,
			EventID:        head.EventID,
			RequestEventID: head.RequestEventID,
			Sequence:       head.Sequence,
			Raw:            data,
			ReceivedAt:     received,
		}
		select {
		case c.events <- event:
		case <-c.closing:
			c.finish(nil)
			return
		}
	}
}

// resolve delivers a correlated result or error to its waiting command. Before
// session.ready, an uncorrelated error (client_occupied) fails the handshake.
func (c *Client) resolve(head envelope, raw json.RawMessage) bool {
	c.mu.Lock()
	id := head.RequestEventID
	if id == "" && head.Type == "error" && !c.handshaken {
		id = c.helloID
	}
	result, ok := c.pending[id]
	if ok {
		delete(c.pending, id)
		if id == c.helloID {
			c.handshaken = true
		}
	}
	c.mu.Unlock()
	if ok {
		result <- reply{envelope: head, raw: raw}
	}
	return ok
}

func (c *Client) pong(pingID string) {
	if pingID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
	defer cancel()
	_ = c.send(ctx, map[string]any{"type": "session.pong", "event_id": newEventID(), "request_event_id": pingID})
}

func (c *Client) finish(err error) {
	select {
	case <-c.closing:
		err = nil
	default:
	}
	c.mu.Lock()
	c.readErr = err
	pending := c.pending
	c.pending = nil
	c.mu.Unlock()
	_ = c.conn.Close()
	failure := err
	if failure == nil {
		failure = ErrClosed
	}
	for _, result := range pending {
		result <- reply{err: failure}
	}
	close(c.events)
	close(c.readerDone)
}

func readError(err error) error {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		return &ClosedError{Code: closeErr.Code}
	}
	if errors.Is(err, websocket.ErrReadLimit) {
		return errors.New("qwen-audio gateway message exceeds size limit")
	}
	return &ClosedError{}
}

func newEventID() string {
	var value [16]byte
	_, _ = rand.Read(value[:])
	return "evt_client_" + hex.EncodeToString(value[:])
}

func bounded(value string) string {
	if len(value) > 200 {
		return value[:200]
	}
	return value
}
