package gateway

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Server push types (shared/protocol/realtime-events.mjs). Task lifecycle
// pushes all start with "task." and carry a full Task snapshot.
const (
	EventVoiceReady          = "voice.ready"
	EventVoiceConnection     = "voice.connection"
	EventVoiceState          = "voice.state"
	EventTurnStarted         = "turn.started"
	EventResponseStarted     = "response.started"
	EventResponseInterrupted = "response.interrupted"
	EventAudioDelta          = "audio.delta"
	EventAudioDone           = "audio.done"
	EventPlaybackClear       = "playback.clear"
	EventTranscriptDelta     = "transcript.delta"
	EventTranscriptFinal     = "transcript.final"
	EventTranscriptDiscard   = "transcript.discard"
	EventToolCall            = "tool.call"
	EventError               = "error"

	EventTaskAccepted          = "task.accepted"
	EventTaskRunning           = "task.running"
	EventTaskDelegated         = "task.delegated"
	EventTaskUpdated           = "task.updated"
	EventTaskProgress          = "task.progress"
	EventTaskCompleted         = "task.completed"
	EventTaskFailed            = "task.failed"
	EventTaskCancelled         = "task.cancelled"
	EventTaskPermissionRequest = "task.permission.requested"
	EventTaskInputRequest      = "task.input.requested"
)

// SpawnThinkingTool is the frontend tool that delegates work to the backend
// Agent; its tool.call events carry the delegated objective.
const SpawnThinkingTool = "spawn_thinking"

// Event is one server push as received.
type Event struct {
	Type           string
	EventID        string
	RequestEventID string
	// Sequence is the session-monotonic replay cursor (Task pushes only), or 0.
	Sequence   int64
	Raw        json.RawMessage
	ReceivedAt time.Time
}

// Decode unmarshals the raw event into v.
func (e Event) Decode(v any) error {
	if err := json.Unmarshal(e.Raw, v); err != nil {
		return fmt.Errorf("decode qwen-audio gateway %s event", bounded(e.Type))
	}
	return nil
}

func (e Event) decodeAs(v any, types ...string) error {
	for _, typ := range types {
		if e.Type == typ {
			return e.Decode(v)
		}
	}
	return fmt.Errorf("qwen-audio gateway event %s is not %s", bounded(e.Type), strings.Join(types, " or "))
}

// VoiceReady reports the realtime frontend's audio format. PCM16 input must be
// sent at InputSampleRate.
type VoiceReady struct {
	InputSampleRate      int    `json:"inputSampleRate"`
	Provider             string `json:"provider"`
	ProviderLabel        string `json:"providerLabel"`
	InterruptionPlaysOut bool   `json:"interruptionPlaysOut"`
	PacedOutputAudio     bool   `json:"pacedOutputAudio"`
}

// VoiceReady decodes voice.ready.
func (e Event) VoiceReady() (VoiceReady, error) {
	var value VoiceReady
	if err := e.decodeAs(&value, EventVoiceReady); err != nil {
		return VoiceReady{}, err
	}
	if value.InputSampleRate <= 0 {
		return VoiceReady{}, errors.New("qwen-audio gateway voice.ready has no input sample rate")
	}
	return value, nil
}

// VoiceConnection is the realtime frontend's connection state: connecting,
// connected or unavailable. The Gateway reports a provider it has blocked
// after a fatal error, and one it is about to reconnect, as unavailable.
type VoiceConnection struct {
	State    string `json:"state"`
	Provider string `json:"provider"`
	Message  string `json:"message"`
}

// VoiceConnection decodes voice.connection.
func (e Event) VoiceConnection() (VoiceConnection, error) {
	var value VoiceConnection
	if err := e.decodeAs(&value, EventVoiceConnection); err != nil {
		return VoiceConnection{}, err
	}
	if value.State == "" {
		return VoiceConnection{}, errors.New("qwen-audio gateway voice.connection has no state")
	}
	return value, nil
}

// VoiceState is the foreground turn state: idle, listening, processing or speaking.
type VoiceState struct {
	State  string `json:"state"`
	TurnID string `json:"turnId"`
	Origin string `json:"origin"`
}

// VoiceState decodes voice.state.
func (e Event) VoiceState() (VoiceState, error) {
	var value VoiceState
	err := e.decodeAs(&value, EventVoiceState)
	return value, err
}

// AudioDelta is one chunk of frontend output audio.
type AudioDelta struct {
	ResponseID string
	TurnID     string
	SampleRate int
	PCM        []byte // little-endian PCM16 mono
}

// AudioDelta decodes audio.delta.
func (e Event) AudioDelta() (AudioDelta, error) {
	var wire struct {
		Audio      string `json:"audio"`
		SampleRate int    `json:"sampleRate"`
		ResponseID string `json:"responseId"`
		TurnID     string `json:"turnId"`
	}
	if err := e.decodeAs(&wire, EventAudioDelta); err != nil {
		return AudioDelta{}, err
	}
	pcm, err := base64.StdEncoding.DecodeString(wire.Audio)
	if err != nil || wire.SampleRate <= 0 || wire.ResponseID == "" {
		return AudioDelta{}, errors.New("invalid qwen-audio gateway audio.delta")
	}
	return AudioDelta{ResponseID: wire.ResponseID, TurnID: wire.TurnID, SampleRate: wire.SampleRate, PCM: pcm}, nil
}

// ResponseRef identifies a frontend response.
type ResponseRef struct {
	ResponseID string `json:"responseId"`
	TurnID     string `json:"turnId"`
}

// Response decodes response.started, response.interrupted or audio.done.
func (e Event) Response() (ResponseRef, error) {
	var value ResponseRef
	if err := e.decodeAs(&value, EventResponseStarted, EventResponseInterrupted, EventAudioDone); err != nil {
		return ResponseRef{}, err
	}
	if value.ResponseID == "" {
		return ResponseRef{}, fmt.Errorf("qwen-audio gateway %s has no response ID", e.Type)
	}
	return value, nil
}

// Transcript is a user or assistant transcript fragment. Delta content is
// incremental; final content is the complete text.
type Transcript struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ResponseID string `json:"responseId"`
	TurnID     string `json:"turnId"`
	Final      bool   `json:"-"`
}

// Transcript decodes transcript.delta or transcript.final.
func (e Event) Transcript() (Transcript, error) {
	var value Transcript
	if err := e.decodeAs(&value, EventTranscriptDelta, EventTranscriptFinal); err != nil {
		return Transcript{}, err
	}
	value.Final = e.Type == EventTranscriptFinal
	return value, nil
}

// ToolCall is a frontend tool-call observation. The Gateway emits it with
// status "received" (with Arguments) and again when the call finishes.
type ToolCall struct {
	CallID     string          `json:"callId"`
	Name       string          `json:"name"`
	Surface    string          `json:"surface"`
	Status     string          `json:"status"`
	Arguments  json.RawMessage `json:"arguments"`
	Result     string          `json:"result"`
	TaskID     string          `json:"taskId"`
	ResponseID string          `json:"responseId"`
	TurnID     string          `json:"turnId"`
	DurationMs float64         `json:"durationMs"`
}

// ToolCall decodes tool.call.
func (e Event) ToolCall() (ToolCall, error) {
	var value ToolCall
	if err := e.decodeAs(&value, EventToolCall); err != nil {
		return ToolCall{}, err
	}
	if value.CallID == "" || value.Name == "" {
		return ToolCall{}, errors.New("invalid qwen-audio gateway tool.call")
	}
	return value, nil
}

// Delegation returns the objective the frontend delegated with spawn_thinking.
// It is false for other tools and for events without arguments.
func (t ToolCall) Delegation() (string, bool) {
	if t.Name != SpawnThinkingTool || len(t.Arguments) == 0 {
		return "", false
	}
	var args struct {
		Objective string `json:"objective"`
	}
	if json.Unmarshal(t.Arguments, &args) != nil || args.Objective == "" {
		return "", false
	}
	return args.Objective, true
}

// TaskSnapshot is the Gateway's public Task. Result holds the backend's
// factual result text once completed; Error holds the failure text.
type TaskSnapshot struct {
	ID string `json:"id"`
	// WorkState is submitted, working, auth_required, input_required,
	// completed, failed or cancelled.
	WorkState string `json:"workState"`
	// Status is the finer lifecycle: scheduled, queued, running, delegated,
	// finalizing, cancelling, completed, failed or cancelled.
	Status        string          `json:"status"`
	Kind          string          `json:"kind"`
	Objective     string          `json:"objective"`
	SessionID     string          `json:"sessionId"`
	TurnID        string          `json:"turnId"`
	CreatedAt     int64           `json:"createdAt"`
	StartedAt     int64           `json:"startedAt"`
	CompletedAt   int64           `json:"completedAt"`
	Result        string          `json:"result"`
	Error         string          `json:"error"`
	Message       string          `json:"message"`
	Delegation    *TaskDelegation `json:"delegation"`
	Authorization *Permission     `json:"authorization"`
	InputRequest  *InputRequest   `json:"inputRequest"`
	// Raw is the complete snapshot, including artifacts and activity.
	Raw json.RawMessage `json:"-"`
}

// Terminal reports whether the Task reached completed, failed or cancelled.
func (t TaskSnapshot) Terminal() bool {
	switch t.WorkState {
	case "completed", "failed", "cancelled":
		return true
	}
	return false
}

// UnmarshalJSON keeps the complete snapshot in Raw.
func (t *TaskSnapshot) UnmarshalJSON(data []byte) error {
	type wire TaskSnapshot
	var value wire
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*t = TaskSnapshot(value)
	t.Raw = append(json.RawMessage(nil), data...)
	return nil
}

// TaskDelegation is the backend delegation summary of a Task.
type TaskDelegation struct {
	Status string `json:"status"`
	Title  string `json:"title"`
}

// Permission is a pending or resolved backend authorization request.
type Permission struct {
	ID       string `json:"id"`
	TaskID   string `json:"taskId"`
	Status   string `json:"status"`
	Category string `json:"category"`
	Summary  string `json:"summary"`
}

// InputRequest is a backend request for user input.
type InputRequest struct {
	ID     string `json:"id"`
	TaskID string `json:"taskId"`
	Status string `json:"status"`
	Kind   string `json:"kind"`
	Mode   string `json:"mode"`
	Prompt string `json:"prompt"`
	URL    string `json:"url"`
}

// TaskEvent is one task.* lifecycle push.
type TaskEvent struct {
	Task       TaskSnapshot  `json:"task"`
	Permission *Permission   `json:"permission"`
	Input      *InputRequest `json:"input"`
	Message    string        `json:"message"`
}

// TaskEvent decodes any task.* push.
func (e Event) TaskEvent() (TaskEvent, error) {
	if !strings.HasPrefix(e.Type, "task.") {
		return TaskEvent{}, fmt.Errorf("qwen-audio gateway event %s is not a Task event", bounded(e.Type))
	}
	var value TaskEvent
	if err := e.Decode(&value); err != nil {
		return TaskEvent{}, err
	}
	if value.Task.ID == "" {
		return TaskEvent{}, fmt.Errorf("qwen-audio gateway %s has no Task", bounded(e.Type))
	}
	return value, nil
}

// ProtocolError is a Gateway error envelope. Command and protocol errors carry
// Code; session errors from the frontend runtime carry only Message.
type ProtocolError struct {
	Code           string
	Message        string
	RequestEventID string
}

func (e *ProtocolError) Error() string {
	code := e.Code
	if code == "" {
		code = "unknown"
	}
	return fmt.Sprintf("qwen-audio gateway error (%s): %s", code, e.Message)
}

// ProtocolError decodes an error push.
func (e Event) ProtocolError() (*ProtocolError, error) {
	if e.Type != EventError {
		return nil, fmt.Errorf("qwen-audio gateway event %s is not an error", bounded(e.Type))
	}
	return decodeProtocolError(e.Raw), nil
}

func decodeProtocolError(raw json.RawMessage) *ProtocolError {
	var wire struct {
		RequestEventID string `json:"request_event_id"`
		Message        any    `json:"message"`
		Error          struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &wire)
	message := wire.Error.Message
	if text, ok := wire.Message.(string); ok && message == "" {
		message = text
	}
	if message == "" {
		message = "request rejected"
	}
	return &ProtocolError{Code: bounded(wire.Error.Code), Message: bounded(message), RequestEventID: wire.RequestEventID}
}
