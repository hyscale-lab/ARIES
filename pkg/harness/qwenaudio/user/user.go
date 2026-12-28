// Package user is the simulated user of a voice-frontend session. It speaks a
// recording to the frontend in real time, listens to what the frontend says
// as a loudspeaker would play it, acknowledges playback, declines questions
// from the backend, and decides when the session is over. It records the
// agent's speech on the instruction audio's timeline for evaluation.
//
// The user does not react to what it hears: it plays its recording through,
// as a benchmark's pre-recorded user does.
package user

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio/gateway"
)

const (
	DefaultChunkDuration   = 20 * time.Millisecond
	DefaultTrailingSilence = 1500 * time.Millisecond
	DefaultListenAfter     = 120 * time.Second
	DefaultQuietDuration   = 5 * time.Second
	DefaultVoiceReadyWait  = 15 * time.Second
	// DefaultUnavailableGrace is how long the frontend's voice connection may
	// stay unavailable before an audio session fails. The Gateway also
	// reports a connection it is about to re-establish as unavailable.
	DefaultUnavailableGrace = 15 * time.Second

	maxRecordingBytes = audio.MaxPCM16Bytes
	tickInterval      = 20 * time.Millisecond
)

// End reasons recorded in Result.EndReason.
const (
	EndSettled       = "settled"        // input done, nothing playing, every Task settled, then quiet
	EndListenElapsed = "listen_elapsed" // ListenAfter passed after the input ended
	EndCanceled      = "canceled"       // the caller's context ended (agent timeout or stop)
	EndSessionError  = "session_error"  // the Gateway closed or failed, or its output could not be recorded
)

// Session is the part of the Gateway client the user drives.
type Session interface {
	Events() <-chan gateway.Event
	Err() error
	InputSampleRate() int
	AppendAudio(context.Context, []byte) error
	PlaybackStarted(context.Context, string) error
	PlaybackEnded(context.Context, string) error
	PlaybackCancelled(context.Context, string, string) error
	CreateTask(context.Context, string) (gateway.TaskSnapshot, error)
	GetTask(context.Context, string) (gateway.TaskSnapshot, error)
	RespondInput(context.Context, string, string, gateway.InputAction, string) (json.RawMessage, error)
	RespondPermission(context.Context, string, gateway.PermissionDecision) (json.RawMessage, error)
}

// Input is what the user says: a recording, or text submitted directly to
// the backend as a Task (the control condition that bypasses the frontend).
type Input struct {
	PCM        []byte // PCM16 mono
	SampleRate int
	Text       string
}

// Options bound the session. Zero values take the defaults above.
type Options struct {
	ChunkDuration   time.Duration
	TrailingSilence time.Duration
	ListenAfter     time.Duration
	QuietDuration   time.Duration
	VoiceReadyWait  time.Duration
	// UnavailableGrace bounds an unavailable voice connection in an audio
	// session; a text session does not use the frontend and ignores it.
	UnavailableGrace time.Duration
	// FallbackInputSampleRate is used when no voice.ready arrives in
	// VoiceReadyWait, e.g. the Gateway health's realtimeInputSampleRate.
	FallbackInputSampleRate int
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Result is the simulated user's record of the session.
type Result struct {
	SchemaVersion    int                    `json:"schema_version"`
	InputKind        string                 `json:"input_kind"` // audio or text
	InputSampleRate  int                    `json:"input_sample_rate,omitempty"`
	InputDurationMS  int64                  `json:"input_duration_ms"`
	OutputSampleRate int                    `json:"output_sample_rate,omitempty"`
	StreamStart      time.Time              `json:"stream_start"`
	InputEnd         time.Time              `json:"input_end"`
	FirstOutputAudio *time.Time             `json:"first_output_audio,omitempty"`
	FirstDelegation  *time.Time             `json:"first_delegation,omitempty"`
	Ended            time.Time              `json:"ended"`
	EndReason        string                 `json:"end_reason"`
	UserTranscripts  []TimedText            `json:"user_transcripts,omitempty"`
	AgentTranscripts []TimedText            `json:"agent_transcripts,omitempty"`
	ToolCalls        []TimedToolCall        `json:"tool_calls,omitempty"`
	Delegations      []TimedText            `json:"delegations,omitempty"`
	Tasks            []gateway.TaskSnapshot `json:"tasks,omitempty"`
	InputsDeclined   int                    `json:"backend_inputs_declined,omitempty"`
	Permissions      int                    `json:"permissions_granted,omitempty"`
	Errors           []string               `json:"errors,omitempty"`
	// HeardSamples counts the frontend audio samples that played, at
	// OutputSampleRate; Recording also holds silence before and between them.
	HeardSamples int `json:"heard_samples"`

	// Recording is the agent's speech as heard, PCM16 mono at
	// OutputSampleRate, whose first sample is StreamStart.
	Recording []byte `json:"-"`
}

// TimedText is a piece of text and when the user received it.
type TimedText struct {
	At         time.Time `json:"at"`
	Text       string    `json:"text"`
	ResponseID string    `json:"response_id,omitempty"`
	TaskID     string    `json:"task_id,omitempty"`
}

// TimedToolCall is a frontend tool call as the Gateway reported it.
type TimedToolCall struct {
	At        time.Time       `json:"at"`
	Name      string          `json:"name"`
	Surface   string          `json:"surface,omitempty"`
	Status    string          `json:"status"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	TaskID    string          `json:"task_id,omitempty"`
}

// CompletedText joins the results of the completed Tasks.
func (r Result) CompletedText() string {
	var parts []string
	for _, task := range r.Tasks {
		if task.WorkState == "completed" && strings.TrimSpace(task.Result) != "" {
			parts = append(parts, task.Result)
		}
	}
	return strings.Join(parts, "\n\n")
}

// CompletedTasks counts Tasks that completed.
func (r Result) CompletedTasks() int {
	count := 0
	for _, task := range r.Tasks {
		if task.WorkState == "completed" {
			count++
		}
	}
	return count
}

// EventSink receives every Gateway event as it arrives, for the event log.
type EventSink func(gateway.Event)

type responseState struct {
	startAt   time.Time // when its first scheduled sample plays; zero before any audio
	started   bool      // playback.started sent
	audioDone bool
	endAt     time.Time // when its last scheduled sample finishes playing
	cancelled bool
	ended     bool // playback.ended or .cancelled sent
}

type speaker struct {
	session   *user
	recording []byte
	rate      int
	playhead  int // samples
	responses map[string]*responseState
	order     []string
	segments  []segment // scheduled audio in play order, for targeted interruptions
}

// segment is one audio delta as scheduled on the loudspeaker.
type segment struct {
	response string
	arrival  int // sample at which it arrived
	start    int // sample at which it starts playing
	pcm      []byte
}

func (g segment) end() int { return g.start + len(g.pcm)/2 }

type user struct {
	ctx     context.Context
	session Session
	options Options
	sink    EventSink
	result  *Result
	speaker speaker

	tasks         map[string]gateway.TaskSnapshot
	notifyPending map[string]bool
	frontendCalls map[string]bool // frontend tool calls received and not yet finished
	unavailable   time.Time       // when the voice connection became unavailable; zero when connected
	outage        error           // an outage that lasted UnavailableGrace, even if it later recovered
	gatewayErrors []string        // error events the Gateway pushed
	lastActivity  time.Time
	inputDone     bool
	sending       bool // the audio sender's result has not been received
}

// Run drives one session to its end and returns the record. The error is
// non-nil when the session could not be driven (send failure, Gateway error,
// cancellation); the Result is still filled in as far as it got.
func Run(ctx context.Context, session Session, input Input, options Options, sink EventSink) (Result, error) {
	options = withDefaults(options)
	result := &Result{SchemaVersion: 1}
	u := &user{ctx: ctx, session: session, options: options, sink: sink, result: result,
		tasks: map[string]gateway.TaskSnapshot{}, notifyPending: map[string]bool{}, frontendCalls: map[string]bool{}}
	u.speaker = speaker{session: u, responses: map[string]*responseState{}}
	err := u.run(input)
	result.Ended = options.Now()
	if err == nil && len(u.gatewayErrors) != 0 {
		// The session ran to its end, so the recording is complete, but the
		// Gateway reported a failure: the run is not a clean measurement.
		err = fmt.Errorf("frontend reported %d error event(s), first: %s", len(u.gatewayErrors), u.gatewayErrors[0])
	}
	if err != nil {
		// Paths that fail on the frontend's output (an unusable audio
		// delta) record the end here.
		if result.EndReason == "" {
			result.EndReason = EndSessionError
		}
		if !result.StreamStart.IsZero() && result.InputEnd.IsZero() {
			result.InputEnd = result.Ended
		}
	}
	for _, id := range slices.Sorted(maps.Keys(u.tasks)) {
		result.Tasks = append(result.Tasks, u.tasks[id])
	}
	// Audio scheduled after the session ended was never heard.
	u.speaker.truncate(result.Ended)
	result.Recording = u.speaker.recording
	// The first audio heard is the first segment left after every clear and
	// the final truncation, not the first delta received.
	firstSample := -1
	for _, g := range u.speaker.segments {
		if len(g.pcm) > 0 && (firstSample < 0 || g.start < firstSample) {
			firstSample = g.start
		}
		result.HeardSamples += len(g.pcm) / 2
	}
	if firstSample >= 0 {
		first := u.speaker.at(firstSample)
		result.FirstOutputAudio = &first
	}
	result.OutputSampleRate = u.speaker.rate
	if err != nil {
		result.Errors = append(result.Errors, err.Error())
	}
	return *result, err
}

func withDefaults(options Options) Options {
	if options.ChunkDuration <= 0 {
		options.ChunkDuration = DefaultChunkDuration
	}
	if options.TrailingSilence < 0 {
		options.TrailingSilence = 0
	} else if options.TrailingSilence == 0 {
		options.TrailingSilence = DefaultTrailingSilence
	}
	if options.ListenAfter <= 0 {
		options.ListenAfter = DefaultListenAfter
	}
	if options.QuietDuration <= 0 {
		options.QuietDuration = DefaultQuietDuration
	}
	if options.VoiceReadyWait <= 0 {
		options.VoiceReadyWait = DefaultVoiceReadyWait
	}
	if options.UnavailableGrace <= 0 {
		options.UnavailableGrace = DefaultUnavailableGrace
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	return options
}

func (u *user) run(input Input) error {
	sent := make(chan error, 1)
	// The sender stops with the session, whichever way it ends.
	senderCtx, stopSender := context.WithCancel(u.ctx)
	defer stopSender()
	switch {
	case len(input.PCM) != 0:
		u.result.InputKind = "audio"
		rate, err := u.awaitInputRate()
		if err != nil {
			return err
		}
		prepared, err := audio.PrepareAudio(input.PCM, input.SampleRate, "pcm16", rate)
		if err != nil {
			return fmt.Errorf("prepare instruction audio: %w", err)
		}
		u.result.InputSampleRate = rate
		u.result.InputDurationMS = int64(len(input.PCM)/2) * 1000 / int64(input.SampleRate)
		u.result.StreamStart = u.options.Now()
		u.lastActivity = u.result.StreamStart
		u.sending = true
		go func() { sent <- u.stream(senderCtx, prepared.Data, rate) }()
	case strings.TrimSpace(input.Text) != "":
		u.result.InputKind = "text"
		u.result.StreamStart = u.options.Now()
		u.lastActivity = u.result.StreamStart
		task, err := u.session.CreateTask(u.ctx, input.Text)
		if err != nil {
			u.result.EndReason = EndSessionError
			u.result.InputEnd = u.options.Now()
			return fmt.Errorf("submit text Task: %w", err)
		}
		u.tasks[task.ID] = task
		u.result.Delegations = append(u.result.Delegations, TimedText{At: u.options.Now(), Text: input.Text, TaskID: task.ID})
		sent <- nil
	default:
		return errors.New("simulated user has no input")
	}
	err := u.listen(sent)
	if u.sending {
		stopSender()
		if sendErr := <-sent; sendErr != nil && !errors.Is(sendErr, context.Canceled) && !errors.Is(sendErr, context.DeadlineExceeded) {
			u.result.Errors = append(u.result.Errors, sendErr.Error())
		}
		u.sending = false
	}
	return err
}

// awaitInputRate waits for voice.ready, handling events meanwhile.
func (u *user) awaitInputRate() (int, error) {
	if rate := u.session.InputSampleRate(); rate > 0 {
		return rate, nil
	}
	timer := time.NewTimer(u.options.VoiceReadyWait)
	defer timer.Stop()
	for {
		select {
		case <-u.ctx.Done():
			u.result.EndReason = EndCanceled
			return 0, u.ctx.Err()
		case <-timer.C:
			// A voice.ready that arrived as the wait ended still wins.
			if rate := u.session.InputSampleRate(); rate > 0 {
				return rate, nil
			}
			for len(u.session.Events()) > 0 {
				event, ok := <-u.session.Events()
				if !ok {
					break
				}
				if err := u.handle(event); err != nil {
					return 0, err
				}
				if rate := u.readyRate(event); rate > 0 {
					return rate, nil
				}
			}
			if u.options.FallbackInputSampleRate > 0 {
				return u.options.FallbackInputSampleRate, nil
			}
			return 0, errors.New("frontend reported no input sample rate")
		case event, ok := <-u.session.Events():
			if !ok {
				u.result.EndReason = EndSessionError
				return 0, sessionClosed(u.session)
			}
			if err := u.handle(event); err != nil {
				return 0, err
			}
			if rate := u.readyRate(event); rate > 0 {
				return rate, nil
			}
		}
	}
}

// readyRate is the input rate once event is a voice.ready. The session's own
// rate is read rather than the event's: the client updates it as events
// arrive, so a voice.ready followed by an outage that is still queued gives
// no rate, and a later voice.ready gives the current connection's rate.
func (u *user) readyRate(event gateway.Event) int {
	if event.Type != gateway.EventVoiceReady {
		return 0
	}
	return u.session.InputSampleRate()
}

// stream sends pcm in real time, on an absolute schedule so that send delays
// do not accumulate, then trailing silence so the frontend's voice activity
// detection ends the turn.
func (u *user) stream(ctx context.Context, pcm []byte, rate int) error {
	chunkBytes := int(int64(rate)*int64(u.options.ChunkDuration)/int64(time.Second)) * 2
	if chunkBytes <= 0 {
		return errors.New("chunk duration is too short for the input sample rate")
	}
	silence := make([]byte, int(int64(rate)*int64(u.options.TrailingSilence)/int64(time.Second))*2)
	payload := append(append([]byte(nil), pcm...), silence...)
	start := u.result.StreamStart
	for index, offset := 0, 0; offset < len(payload); index, offset = index+1, offset+chunkBytes {
		due := start.Add(time.Duration(index) * u.options.ChunkDuration)
		if wait := due.Sub(u.options.Now()); wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		end := min(offset+chunkBytes, len(payload))
		if err := u.session.AppendAudio(ctx, payload[offset:end]); err != nil {
			return fmt.Errorf("send instruction audio: %w", err)
		}
	}
	return nil
}

func (u *user) listen(sent <-chan error) error {
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-u.ctx.Done():
			u.result.EndReason = EndCanceled
			if !u.inputDone {
				u.result.InputEnd = u.options.Now()
			}
			return u.ctx.Err()
		case err := <-sent:
			sent = nil
			u.sending = false
			if err != nil {
				u.result.InputEnd = u.options.Now()
				// The sender stops on the run's own cancellation too.
				if u.ctx.Err() != nil {
					u.result.EndReason = EndCanceled
					return u.ctx.Err()
				}
				u.result.EndReason = EndSessionError
				return err
			}
			u.inputDone = true
			u.result.InputEnd = u.options.Now()
			u.lastActivity = u.result.InputEnd
		case event, ok := <-u.session.Events():
			if !ok {
				u.result.EndReason = EndSessionError
				if !u.inputDone {
					u.result.InputEnd = u.options.Now()
				}
				return sessionClosed(u.session)
			}
			if err := u.handle(event); err != nil {
				return err
			}
		case <-ticker.C:
			// Apply events already queued (an interruption, a reconnection)
			// before sending receipts or judging the session.
			handled, err := u.drain()
			if err != nil {
				return err
			}
			now := u.options.Now()
			if err := u.speaker.tick(now); err != nil {
				return err
			}
			if err := u.unavailableTooLong(now); err != nil {
				u.result.EndReason = EndSessionError
				if !u.inputDone {
					u.result.InputEnd = now
				}
				return err
			}
			if !u.inputDone {
				continue
			}
			// The limit holds even while the frontend keeps sending.
			if now.Sub(u.result.InputEnd) >= u.options.ListenAfter {
				// The time limit holds, but events already received are recorded.
				if _, err := u.drain(); err != nil {
					return err
				}
				u.result.EndReason = EndListenElapsed
				// The limit can come before the grace period; an audio session
				// still without its voice connection did not end cleanly.
				if err := u.unavailableTooLong(now); err != nil {
					return err
				}
				if u.result.InputKind == "audio" && !u.unavailable.IsZero() {
					return fmt.Errorf("frontend voice connection unavailable at the listening limit, for %s", now.Sub(u.unavailable).Round(time.Second))
				}
				return nil
			}
			if handled {
				continue
			}
			if u.settled(now) {
				// An event that arrived while settling was being decided still
				// belongs to the session and may restart the quiet period.
				if handled, err := u.drain(); err != nil {
					return err
				} else if handled {
					continue
				}
				u.result.EndReason = EndSettled
				return nil
			}
		}
	}
}

// drain handles the events queued when it is called, without waiting, and
// reports whether there were any. Events queued meanwhile wait for the next
// drain, so a busy frontend cannot hold off the caller's checks.
func (u *user) drain() (bool, error) {
	handled := false
	for pending := len(u.session.Events()); pending > 0; pending-- {
		event, ok := <-u.session.Events()
		if !ok {
			break
		}
		handled = true
		if err := u.handle(event); err != nil {
			return handled, err
		}
	}
	return handled, nil
}

// unavailableTooLong fails an audio session whose frontend voice connection
// has stayed unavailable for UnavailableGrace: the Gateway blocks a provider
// after a fatal error (bad credentials, rejected configuration) without
// closing the client's socket. A text session does not use the frontend.
func (u *user) unavailableTooLong(now time.Time) error {
	if u.outage != nil {
		return u.outage
	}
	if u.result.InputKind != "audio" || u.unavailable.IsZero() || now.Sub(u.unavailable) < u.options.UnavailableGrace {
		return nil
	}
	return fmt.Errorf("frontend voice connection unavailable for %s", now.Sub(u.unavailable).Round(time.Second))
}

func sessionClosed(session Session) error {
	if err := session.Err(); err != nil {
		return fmt.Errorf("frontend session closed: %w", err)
	}
	return errors.New("frontend session closed")
}

// settled reports that nothing more is expected: no audio is playing or
// pending, no frontend tool call is running, the voice connection is up,
// every Task is final with its result announced, and the session has been
// quiet for QuietDuration.
func (u *user) settled(now time.Time) bool {
	if now.Sub(u.lastActivity) < u.options.QuietDuration || u.speaker.busy(now) || len(u.frontendCalls) != 0 {
		return false
	}
	if u.result.InputKind == "audio" && !u.unavailable.IsZero() {
		return false
	}
	for id, task := range u.tasks {
		if !task.Terminal() || u.notifyPending[id] {
			return false
		}
	}
	return true
}

// handle applies one event. A malformed event is recorded and skipped; only a
// failure that makes the recording unusable ends the session.
func (u *user) handle(event gateway.Event) error {
	if u.sink != nil {
		u.sink(event)
	}
	at := event.ReceivedAt
	if at.IsZero() {
		at = u.options.Now()
	}
	// An event handled late keeps its receive time but does not move the
	// quiet period back.
	if at.After(u.lastActivity) {
		u.lastActivity = at
	}
	switch event.Type {
	case gateway.EventAudioDelta:
		delta, err := event.AudioDelta()
		if err != nil {
			u.result.Errors = append(u.result.Errors, err.Error())
			return nil
		}
		return u.speaker.play(delta, at)
	case gateway.EventResponseStarted:
		if ref, err := event.Response(); err == nil {
			u.speaker.response(ref.ResponseID)
		}
	case gateway.EventAudioDone:
		if ref, err := event.Response(); err == nil {
			u.speaker.response(ref.ResponseID).audioDone = true
		}
	case gateway.EventPlaybackClear:
		return u.speaker.interrupt("", at)
	case gateway.EventResponseInterrupted:
		// Only a named response is cut off; a malformed push is not a clear.
		ref, err := event.Response()
		if err != nil {
			u.result.Errors = append(u.result.Errors, err.Error())
			return nil
		}
		return u.speaker.interrupt(ref.ResponseID, at)
	case gateway.EventVoiceConnection:
		connection, err := event.VoiceConnection()
		if err != nil {
			u.result.Errors = append(u.result.Errors, err.Error())
			return nil
		}
		switch connection.State {
		case "unavailable":
			if u.unavailable.IsZero() {
				u.unavailable = at
				if u.result.InputKind == "audio" {
					u.result.Errors = append(u.result.Errors, strings.TrimSpace("frontend voice connection unavailable "+connection.Message))
				}
			}
		case "connected":
			// A recovery after the grace period does not undo the outage.
			if !u.unavailable.IsZero() && u.result.InputKind == "audio" && at.Sub(u.unavailable) >= u.options.UnavailableGrace && u.outage == nil {
				u.outage = fmt.Errorf("frontend voice connection was unavailable for %s", at.Sub(u.unavailable).Round(time.Second))
			}
			u.unavailable = time.Time{}
		}
	case gateway.EventTranscriptFinal:
		transcript, err := event.Transcript()
		if err != nil {
			u.result.Errors = append(u.result.Errors, err.Error())
			return nil
		}
		entry := TimedText{At: at, Text: transcript.Content, ResponseID: transcript.ResponseID}
		if transcript.Role == "user" {
			u.result.UserTranscripts = append(u.result.UserTranscripts, entry)
		} else {
			u.result.AgentTranscripts = append(u.result.AgentTranscripts, entry)
		}
	case gateway.EventToolCall:
		call, err := event.ToolCall()
		if err != nil {
			u.result.Errors = append(u.result.Errors, err.Error())
			return nil
		}
		u.result.ToolCalls = append(u.result.ToolCalls, TimedToolCall{At: at, Name: call.Name, Surface: call.Surface, Status: call.Status, Arguments: call.Arguments, TaskID: call.TaskID})
		// A frontend call has no Task; the session waits for its result
		// (the Gateway reports received, then completed or failed).
		if call.Surface == "frontend" && call.CallID != "" {
			if call.Status == "received" {
				u.frontendCalls[call.CallID] = true
			} else {
				delete(u.frontendCalls, call.CallID)
			}
		}
		if objective, ok := call.Delegation(); ok && call.Status == "received" {
			u.result.Delegations = append(u.result.Delegations, TimedText{At: at, Text: objective})
			if u.result.FirstDelegation == nil {
				first := at
				u.result.FirstDelegation = &first
			}
		}
	case gateway.EventError:
		// Errors that answer a pending command reach that command; this one is
		// unsolicited or rejects a fire-and-forget message (audio, receipts).
		if protocolErr, err := event.ProtocolError(); err == nil && protocolErr != nil {
			u.result.Errors = append(u.result.Errors, protocolErr.Error())
			u.gatewayErrors = append(u.gatewayErrors, protocolErr.Error())
		}
	}
	if strings.HasPrefix(event.Type, "task.") {
		return u.task(event)
	}
	return nil
}

// replyContext bounds a wait for the Gateway's reply by the listening limit
// once the input has ended, so a slow reply cannot hold the session open past
// it; the next tick then ends the session as listen_elapsed.
func (u *user) replyContext() (context.Context, context.CancelFunc) {
	if !u.inputDone {
		return context.WithCancel(u.ctx)
	}
	remaining := u.result.InputEnd.Add(u.options.ListenAfter).Sub(u.options.Now())
	return context.WithTimeout(u.ctx, remaining)
}

func (u *user) task(event gateway.Event) error {
	// Not every task.* push carries a Task snapshot; one that does but does
	// not decode is recorded and skipped, like any malformed event.
	var envelope struct {
		Task json.RawMessage `json:"task"`
	}
	if err := json.Unmarshal(event.Raw, &envelope); err != nil {
		u.result.Errors = append(u.result.Errors, fmt.Sprintf("decode %s: %v", event.Type, err))
		return nil
	}
	if len(envelope.Task) == 0 || string(envelope.Task) == "null" {
		return nil
	}
	taskEvent, err := event.TaskEvent()
	if err != nil {
		u.result.Errors = append(u.result.Errors, err.Error())
		return nil
	}
	id := taskEvent.Task.ID
	u.tasks[id] = taskEvent.Task
	switch event.Type {
	case "task.notification.pending":
		u.notifyPending[id] = true
	case "task.notification.delivered":
		delete(u.notifyPending, id)
	case gateway.EventTaskInputRequest:
		request := taskEvent.Input
		if request == nil {
			request = taskEvent.Task.InputRequest
		}
		if request != nil && request.ID != "" {
			ctx, cancel := u.replyContext()
			_, err := u.session.RespondInput(ctx, id, request.ID, gateway.InputDecline, "")
			cancel()
			if err != nil {
				u.result.Errors = append(u.result.Errors, "decline backend input: "+err.Error())
			} else {
				u.result.InputsDeclined++
			}
		}
	case gateway.EventTaskPermissionRequest:
		permission := taskEvent.Permission
		if permission == nil {
			permission = taskEvent.Task.Authorization
		}
		if permission != nil && permission.ID != "" {
			// The backend already runs with full permissions in its sandbox;
			// a remaining request is granted for this Task only.
			ctx, cancel := u.replyContext()
			_, err := u.session.RespondPermission(ctx, permission.ID, gateway.PermissionTask)
			cancel()
			if err != nil {
				u.result.Errors = append(u.result.Errors, "grant backend permission: "+err.Error())
			} else {
				u.result.Permissions++
			}
		}
	}
	return nil
}

func (s *speaker) response(id string) *responseState {
	state, ok := s.responses[id]
	if !ok {
		state = &responseState{}
		s.responses[id] = state
		s.order = append(s.order, id)
	}
	return state
}

// play schedules delta on the loudspeaker: it starts when it arrives or when
// earlier audio finishes, whichever is later, and plays in real time.
func (s *speaker) play(delta gateway.AudioDelta, at time.Time) error {
	u := s.session
	state := s.response(delta.ResponseID)
	if state.cancelled || len(delta.PCM) == 0 {
		return nil
	}
	if s.rate == 0 {
		s.rate = delta.SampleRate
		if s.rate <= 0 {
			return errors.New("frontend audio has no sample rate")
		}
	}
	pcm := delta.PCM
	if delta.SampleRate != s.rate {
		prepared, err := audio.PrepareAudio(pcm, delta.SampleRate, "pcm16", s.rate)
		if err != nil {
			return fmt.Errorf("resample frontend audio: %w", err)
		}
		pcm = prepared.Data
	}
	arrival := int(at.Sub(u.result.StreamStart).Seconds() * float64(s.rate))
	start := max(s.playhead, arrival, 0)
	end := start + len(pcm)/2
	if end*2 > maxRecordingBytes {
		return errors.New("frontend audio exceeds the recording limit")
	}
	if need := end * 2; need > len(s.recording) {
		s.recording = append(s.recording, make([]byte, need-len(s.recording))...)
	}
	copy(s.recording[start*2:], pcm)
	s.playhead = end
	s.segments = append(s.segments, segment{response: delta.ResponseID, arrival: max(arrival, 0), start: start, pcm: pcm})
	state.endAt = s.at(end)
	if state.startAt.IsZero() {
		// playback.started goes out when this audio becomes audible (tick).
		state.startAt = s.at(start)
	}
	return nil
}

// at is the time at which sample plays.
func (s *speaker) at(sample int) time.Time {
	return s.session.result.StreamStart.Add(time.Duration(float64(sample) / float64(s.rate) * float64(time.Second)))
}

// sample is the recording position playing at time at.
func (s *speaker) sample(at time.Time) int {
	if s.rate <= 0 {
		return 0
	}
	return max(int(at.Sub(s.session.result.StreamStart).Seconds()*float64(s.rate)), 0)
}

// truncate drops audio that had not played by time at.
func (s *speaker) truncate(at time.Time) {
	now := s.sample(at)
	if now >= s.playhead {
		return
	}
	clear(s.recording[now*2 : s.playhead*2])
	s.recording = s.recording[:now*2]
	s.playhead = now
	kept := s.segments[:0]
	for _, g := range s.segments {
		if g.start >= now {
			continue
		}
		if g.end() > now {
			g.pcm = g.pcm[:(now-g.start)*2]
		}
		kept = append(kept, g)
	}
	s.segments = kept
}

// interrupt stops responses the frontend cut off, as a client clears its
// playback queue. An empty id (playback.clear) drops every response's audio
// not yet played. A named response loses only its own unplayed audio; other
// responses' unplayed audio moves up to fill the gap, as it would play.
func (s *speaker) interrupt(id string, at time.Time) error {
	u := s.session
	if id == "" {
		s.truncate(at)
	} else if now := s.sample(at); now < s.playhead && s.hasUnplayed(id, now) {
		s.relayout(id, now)
	}
	for _, rid := range s.order {
		state := s.responses[rid]
		if (id != "" && rid != id) || state.ended {
			continue
		}
		state.cancelled, state.ended = true, true
		// Audio that became audible before the cut gets its start receipt
		// first; audio still queued behind another response never played.
		if !state.started && rid != "" && !state.startAt.IsZero() && !at.Before(state.startAt) {
			state.started = true
			if err := u.session.PlaybackStarted(u.ctx, rid); err != nil {
				u.result.Errors = append(u.result.Errors, "playback.started: "+err.Error())
			}
		}
		if state.started && rid != "" {
			if err := u.session.PlaybackCancelled(u.ctx, rid, "interrupted"); err != nil {
				u.result.Errors = append(u.result.Errors, "playback.cancelled: "+err.Error())
			}
		}
	}
	return nil
}

func (s *speaker) hasUnplayed(id string, now int) bool {
	for _, g := range s.segments {
		if g.response == id && g.end() > now {
			return true
		}
	}
	return false
}

// relayout removes response id's audio after sample now and reschedules the
// other responses' unplayed audio: each starts when it arrived or when the
// audio before it finishes, whichever is later.
func (s *speaker) relayout(id string, now int) {
	var tail []segment
	kept := s.segments[:0]
	for _, g := range s.segments {
		switch {
		case g.end() <= now:
			kept = append(kept, g)
		case g.start < now:
			// Partly played: the played part stays; the rest follows it.
			kept = append(kept, segment{response: g.response, arrival: g.arrival, start: g.start, pcm: g.pcm[:(now-g.start)*2]})
			if g.response != id {
				tail = append(tail, segment{response: g.response, arrival: now, pcm: g.pcm[(now-g.start)*2:]})
			}
		case g.response != id:
			tail = append(tail, g)
		}
	}
	clear(s.recording[now*2 : s.playhead*2])
	s.recording = s.recording[:now*2]
	cursor := now
	for _, g := range tail {
		g.start = max(cursor, g.arrival)
		if need := g.end() * 2; need > len(s.recording) {
			s.recording = append(s.recording, make([]byte, need-len(s.recording))...)
		}
		copy(s.recording[g.start*2:], g.pcm)
		cursor = g.end()
		kept = append(kept, g)
	}
	s.segments = kept
	s.playhead = cursor
	ends, starts := map[string]int{}, map[string]int{}
	for _, g := range s.segments {
		ends[g.response] = max(ends[g.response], g.end())
		if first, ok := starts[g.response]; !ok || g.start < first {
			starts[g.response] = g.start
		}
	}
	for rid, end := range ends {
		if state, ok := s.responses[rid]; ok && rid != id {
			state.endAt = s.at(end)
			if !state.started {
				state.startAt = s.at(starts[rid])
			}
		}
	}
}

// tick acknowledges responses whose audio has become audible
// (playback.started) or finished playing (playback.ended).
func (s *speaker) tick(now time.Time) error {
	u := s.session
	for _, id := range s.order {
		state := s.responses[id]
		if id == "" || state.ended || state.cancelled {
			continue
		}
		if !state.started && !state.startAt.IsZero() && !now.Before(state.startAt) {
			state.started = true
			if err := u.session.PlaybackStarted(u.ctx, id); err != nil {
				u.result.Errors = append(u.result.Errors, "playback.started: "+err.Error())
			}
		}
		if !state.audioDone || !state.started || now.Before(state.endAt) {
			continue
		}
		state.ended = true
		if err := u.session.PlaybackEnded(u.ctx, id); err != nil {
			u.result.Errors = append(u.result.Errors, "playback.ended: "+err.Error())
		}
	}
	return nil
}

// busy reports a response still generating, or scheduled audio not yet
// acknowledged as ended.
func (s *speaker) busy(now time.Time) bool {
	for _, state := range s.responses {
		if state.cancelled || state.ended {
			continue
		}
		if !state.audioDone || !state.startAt.IsZero() {
			return true
		}
	}
	return false
}
