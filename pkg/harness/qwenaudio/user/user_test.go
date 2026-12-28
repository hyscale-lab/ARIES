package user

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio/gateway"
)

type fakeSession struct {
	mu        sync.Mutex
	events    chan gateway.Event
	rate      int
	appended  [][]byte
	firstSend time.Time
	calls     []string
	onAppend  func(count int)
	created   []string
	err       error
	// replyDelay holds RespondInput until it passes or the context ends.
	replyDelay time.Duration
}

func newFake(rate int) *fakeSession {
	return &fakeSession{events: make(chan gateway.Event, 256), rate: rate}
}

func (f *fakeSession) push(typ string, payload map[string]any) {
	f.pushAt(typ, payload, time.Now())
}

// pushAt queues an event; like the client, it updates the session's input
// rate as the event arrives, before the user handles it.
func (f *fakeSession) pushAt(typ string, payload map[string]any, at time.Time) {
	payload["type"] = typ
	raw, _ := json.Marshal(payload)
	f.mu.Lock()
	switch {
	case typ == gateway.EventVoiceReady:
		if rate, ok := payload["inputSampleRate"].(int); ok {
			f.rate = rate
		}
	case typ == gateway.EventVoiceConnection && payload["state"] == "unavailable":
		f.rate = 0
	}
	f.mu.Unlock()
	f.events <- gateway.Event{Type: typ, Raw: raw, ReceivedAt: at}
}

func (f *fakeSession) record(call string) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
}

func (f *fakeSession) Events() <-chan gateway.Event { return f.events }
func (f *fakeSession) Err() error                   { return f.err }
func (f *fakeSession) InputSampleRate() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rate
}
func (f *fakeSession) AppendAudio(_ context.Context, pcm []byte) error {
	f.mu.Lock()
	if len(f.appended) == 0 {
		f.firstSend = time.Now()
	}
	f.appended = append(f.appended, append([]byte(nil), pcm...))
	count := len(f.appended)
	hook := f.onAppend
	f.mu.Unlock()
	if hook != nil {
		hook(count)
	}
	return nil
}
func (f *fakeSession) PlaybackStarted(_ context.Context, id string) error {
	f.record("started:" + id)
	return nil
}
func (f *fakeSession) PlaybackEnded(_ context.Context, id string) error {
	f.record("ended:" + id)
	return nil
}
func (f *fakeSession) PlaybackCancelled(_ context.Context, id, reason string) error {
	f.record("cancelled:" + id + ":" + reason)
	return nil
}
func (f *fakeSession) CreateTask(_ context.Context, text string) (gateway.TaskSnapshot, error) {
	f.mu.Lock()
	f.created = append(f.created, text)
	f.mu.Unlock()
	return gateway.TaskSnapshot{ID: "task-direct", WorkState: "submitted"}, nil
}
func (f *fakeSession) GetTask(context.Context, string) (gateway.TaskSnapshot, error) {
	return gateway.TaskSnapshot{}, errors.New("unused")
}
func (f *fakeSession) RespondInput(ctx context.Context, task, input string, action gateway.InputAction, _ string) (json.RawMessage, error) {
	f.record("input:" + task + ":" + input + ":" + string(action))
	if f.replyDelay > 0 {
		select {
		case <-time.After(f.replyDelay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, nil
}
func (f *fakeSession) RespondPermission(_ context.Context, id string, decision gateway.PermissionDecision) (json.RawMessage, error) {
	f.record("permission:" + id + ":" + string(decision))
	return nil, nil
}

func (f *fakeSession) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func tone(samples int) []byte {
	pcm := make([]byte, samples*2)
	for i := range samples {
		pcm[2*i], pcm[2*i+1] = 0x10, 0x01
	}
	return pcm
}

func fastOptions() Options {
	return Options{ChunkDuration: 20 * time.Millisecond, TrailingSilence: 20 * time.Millisecond, QuietDuration: 100 * time.Millisecond, ListenAfter: 3 * time.Second}
}

func task(id, workState, result string) map[string]any {
	return map[string]any{"task": map[string]any{"id": id, "workState": workState, "status": workState, "result": result}}
}

func TestRunStreamsInRealTimeRecordsHeardAudioAndSettlesAfterTheAnnouncement(t *testing.T) {
	fake := newFake(16000)
	input := tone(1600) // 100 ms at 16 kHz
	fake.onAppend = func(count int) {
		if count != 2 {
			return
		}
		go func() {
			fake.push(gateway.EventResponseStarted, map[string]any{"responseId": "r1"})
			fake.push(gateway.EventAudioDelta, map[string]any{"responseId": "r1", "sampleRate": 24000, "audio": base64.StdEncoding.EncodeToString(tone(1200))})
			fake.push(gateway.EventAudioDone, map[string]any{"responseId": "r1"})
			fake.push(gateway.EventToolCall, map[string]any{"callId": "c1", "name": "spawn_thinking", "surface": "backend", "status": "received", "arguments": map[string]any{"objective": "track order CAT"}})
			fake.push("task.accepted", task("t1", "submitted", ""))
			time.Sleep(150 * time.Millisecond)
			fake.push(gateway.EventTaskCompleted, task("t1", "completed", "Out for delivery"))
			fake.push("task.notification.pending", task("t1", "completed", "Out for delivery"))
			time.Sleep(150 * time.Millisecond)
			fake.push("task.notification.delivered", task("t1", "completed", "Out for delivery"))
		}()
	}
	var sunk int
	delivered := false
	started := time.Now()
	result, err := Run(context.Background(), fake, Input{PCM: input, SampleRate: 16000}, fastOptions(), func(event gateway.Event) {
		sunk++
		if event.Type == "task.notification.delivered" {
			delivered = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.EndReason != EndSettled {
		t.Fatalf("end reason = %q, errors %v", result.EndReason, result.Errors)
	}
	var sent int
	for _, chunk := range fake.appended {
		if len(chunk) > 640 {
			t.Fatalf("chunk of %d bytes exceeds 20 ms at 16 kHz", len(chunk))
		}
		sent += len(chunk)
	}
	if sent != len(input)+640 {
		t.Fatalf("sent %d bytes, want input plus 20 ms of silence (%d)", sent, len(input)+640)
	}
	if elapsed := result.InputEnd.Sub(result.StreamStart); elapsed < 100*time.Millisecond {
		t.Fatalf("120 ms of audio was sent in %v, faster than real time", elapsed)
	}
	if !result.StreamStart.Equal(result.StreamStart) || result.StreamStart.Before(started) {
		t.Fatalf("stream start %v precedes Run", result.StreamStart)
	}
	if result.OutputSampleRate != 24000 || result.FirstOutputAudio == nil {
		t.Fatalf("output rate %d, first audio %v", result.OutputSampleRate, result.FirstOutputAudio)
	}
	first := 0
	for first*2 < len(result.Recording) && result.Recording[first*2] == 0 {
		first++
	}
	reported := int(result.FirstOutputAudio.Sub(result.StreamStart).Seconds() * 24000)
	if first == 0 || len(result.Recording) != (first+1200)*2 || first-reported > 1 || reported-first > 1 {
		t.Fatalf("recording %d bytes with audio from sample %d (reported %d); want silence then the 1200-sample response", len(result.Recording), first, reported)
	}
	calls := strings.Join(fake.callList(), ",")
	if !strings.Contains(calls, "started:r1") || !strings.Contains(calls, "ended:r1") {
		t.Fatalf("playback receipts = %s", calls)
	}
	if len(result.Delegations) != 1 || result.Delegations[0].Text != "track order CAT" || result.FirstDelegation == nil {
		t.Fatalf("delegations = %#v", result.Delegations)
	}
	if result.CompletedTasks() != 1 || result.CompletedText() != "Out for delivery" || sunk == 0 {
		t.Fatalf("tasks = %#v, events sunk %d", result.Tasks, sunk)
	}
	if !delivered {
		t.Fatal("the session ended before the result was announced")
	}
}

func TestRunEndsAfterListenAfterWhileATaskIsStillRunning(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count == 1 {
			fake.push("task.accepted", task("t1", "working", ""))
		}
	}
	options := fastOptions()
	options.ListenAfter = 200 * time.Millisecond
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, options, nil)
	if err != nil || result.EndReason != EndListenElapsed {
		t.Fatalf("end reason %q, err %v", result.EndReason, err)
	}
	if got := result.Ended.Sub(result.InputEnd); got < 200*time.Millisecond {
		t.Fatalf("ended %v after the input, before ListenAfter", got)
	}
}

func TestRunInterruptionDropsUnplayedAudioAndCancelsPlayback(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count != 1 {
			return
		}
		fake.push(gateway.EventResponseStarted, map[string]any{"responseId": "r1"})
		fake.push(gateway.EventAudioDelta, map[string]any{"responseId": "r1", "sampleRate": 24000, "audio": base64.StdEncoding.EncodeToString(tone(24000))})
		fake.push(gateway.EventResponseInterrupted, map[string]any{"responseId": "r1"})
		fake.push(gateway.EventAudioDelta, map[string]any{"responseId": "r1", "sampleRate": 24000, "audio": base64.StdEncoding.EncodeToString(tone(2400))})
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, fastOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Recording) >= 24000*2 {
		t.Fatalf("recording kept %d bytes of a response interrupted within milliseconds", len(result.Recording))
	}
	if calls := strings.Join(fake.callList(), ","); !strings.Contains(calls, "cancelled:r1:interrupted") || strings.Contains(calls, "ended:r1") {
		t.Fatalf("receipts = %s", calls)
	}
}

func TestRunDeclinesBackendQuestionsAndGrantsRemainingPermissions(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count != 1 {
			return
		}
		input := task("t1", "input_required", "")
		input["input"] = map[string]any{"id": "q1", "taskId": "t1", "prompt": "Which order?"}
		fake.push(gateway.EventTaskInputRequest, input)
		permission := task("t1", "auth_required", "")
		permission["permission"] = map[string]any{"id": "p1", "taskId": "t1"}
		fake.push(gateway.EventTaskPermissionRequest, permission)
		fake.push(gateway.EventTaskFailed, task("t1", "failed", ""))
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, fastOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(fake.callList(), ",")
	if !strings.Contains(calls, "input:t1:q1:decline") || !strings.Contains(calls, "permission:p1:task") || result.InputsDeclined != 1 || result.Permissions != 1 {
		t.Fatalf("calls %s, result %#v", calls, result)
	}
	if result.CompletedTasks() != 0 || result.EndReason != EndSettled {
		t.Fatalf("a failed task should settle without completing: %#v", result)
	}
}

func TestRunTextInputSubmitsATaskWithoutAudio(t *testing.T) {
	fake := newFake(0)
	go func() {
		time.Sleep(50 * time.Millisecond)
		fake.push(gateway.EventTaskCompleted, task("task-direct", "completed", "done"))
	}()
	result, err := Run(context.Background(), fake, Input{Text: "fix the repo"}, fastOptions(), nil)
	if err != nil || result.InputKind != "text" || len(fake.created) != 1 || fake.created[0] != "fix the repo" || len(fake.appended) != 0 {
		t.Fatalf("result %#v, created %v, err %v", result, fake.created, err)
	}
	if result.CompletedText() != "done" || result.EndReason != EndSettled {
		t.Fatalf("result = %#v", result)
	}
}

func TestRunWaitsForVoiceReadyAndFallsBack(t *testing.T) {
	fake := newFake(0)
	go fake.push(gateway.EventVoiceReady, map[string]any{"inputSampleRate": 24000})
	result, err := Run(context.Background(), fake, Input{PCM: tone(1600), SampleRate: 16000}, fastOptions(), nil)
	if err != nil || result.InputSampleRate != 24000 {
		t.Fatalf("input rate %d, err %v", result.InputSampleRate, err)
	}

	fallback := newFake(0)
	options := fastOptions()
	options.VoiceReadyWait = 30 * time.Millisecond
	options.FallbackInputSampleRate = 16000
	if result, err := Run(context.Background(), fallback, Input{PCM: tone(320), SampleRate: 16000}, options, nil); err != nil || result.InputSampleRate != 16000 {
		t.Fatalf("fallback rate %d, err %v", result.InputSampleRate, err)
	}
	options.FallbackInputSampleRate = 0
	if _, err := Run(context.Background(), newFake(0), Input{PCM: tone(320), SampleRate: 16000}, options, nil); err == nil {
		t.Fatal("a session without an input rate was driven")
	}
}

func TestRunReportsCancellationAndSessionLoss(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	result, err := Run(ctx, newFake(16000), Input{PCM: tone(16000), SampleRate: 16000}, fastOptions(), nil)
	if !errors.Is(err, context.DeadlineExceeded) || result.EndReason != EndCanceled {
		t.Fatalf("end %q, err %v", result.EndReason, err)
	}

	lost := newFake(16000)
	lost.err = errors.New("closed 4003")
	lost.onAppend = func(count int) {
		if count == 1 {
			close(lost.events)
		}
	}
	result, err = Run(context.Background(), lost, Input{PCM: tone(3200), SampleRate: 16000}, fastOptions(), nil)
	if err == nil || !strings.Contains(err.Error(), "closed 4003") || result.EndReason != EndSessionError {
		t.Fatalf("end %q, err %v", result.EndReason, err)
	}
}

func TestRunSkipsTaskPushesWithoutASnapshotAndRecordsMalformedOnes(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count != 1 {
			return
		}
		fake.push("task.notification.delivered", map[string]any{"message": "no snapshot here"})
		fake.push(gateway.EventTaskUpdated, map[string]any{"task": map[string]any{"workState": "working"}})
		fake.push(gateway.EventTaskCompleted, task("t1", "completed", "done"))
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, fastOptions(), nil)
	if err != nil || result.CompletedTasks() != 1 {
		t.Fatalf("result %#v, err %v", result, err)
	}
	if len(result.Errors) != 1 || !strings.Contains(result.Errors[0], "has no Task") {
		t.Fatalf("errors = %v, want only the malformed snapshot recorded", result.Errors)
	}
}

func audioDelta(id string, samples int) map[string]any {
	return map[string]any{"responseId": id, "sampleRate": 24000, "audio": base64.StdEncoding.EncodeToString(tone(samples))}
}

func TestRunKeepsOnlyAudioPlayedBeforeTheSessionEnded(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count == 1 {
			fake.push(gateway.EventResponseStarted, map[string]any{"responseId": "r1"})
			fake.push(gateway.EventAudioDelta, audioDelta("r1", 48000)) // two seconds
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	result, err := Run(ctx, fake, Input{PCM: tone(16000), SampleRate: 16000}, fastOptions(), nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	heard := int(result.Ended.Sub(result.StreamStart).Seconds()*24000) * 2
	if len(result.Recording) == 0 || len(result.Recording) > heard+2 {
		t.Fatalf("recording %d bytes, but only %d bytes could have played by the end", len(result.Recording), heard)
	}
}

func TestRunWaitsForFrontendToolCallsBeforeSettling(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count != 1 {
			return
		}
		go func() {
			fake.push(gateway.EventToolCall, map[string]any{"callId": "f1", "name": "search_flights", "surface": "frontend", "status": "received"})
			time.Sleep(400 * time.Millisecond)
			fake.push(gateway.EventToolCall, map[string]any{"callId": "f1", "name": "search_flights", "surface": "frontend", "status": "completed"})
		}()
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, fastOptions(), nil)
	if err != nil || result.EndReason != EndSettled {
		t.Fatalf("end %q, err %v", result.EndReason, err)
	}
	last := result.ToolCalls[len(result.ToolCalls)-1]
	if last.Status != "completed" || result.Ended.Before(last.At) {
		t.Fatalf("settled before the frontend call finished: %#v", result.ToolCalls)
	}
}

func TestRunFailsWhenTheVoiceConnectionStaysUnavailable(t *testing.T) {
	options := fastOptions()
	options.UnavailableGrace = 150 * time.Millisecond

	blocked := newFake(16000)
	blocked.onAppend = func(count int) {
		if count == 1 {
			blocked.push(gateway.EventVoiceConnection, map[string]any{"state": "unavailable", "provider": "openai", "message": "invalid_api_key"})
		}
	}
	result, err := Run(context.Background(), blocked, Input{PCM: tone(320), SampleRate: 16000}, options, nil)
	if err == nil || !strings.Contains(err.Error(), "unavailable") || result.EndReason != EndSessionError {
		t.Fatalf("end %q, err %v", result.EndReason, err)
	}

	recovered := newFake(16000)
	recovered.onAppend = func(count int) {
		if count == 1 {
			recovered.push(gateway.EventVoiceConnection, map[string]any{"state": "unavailable", "provider": "openai"})
			recovered.push(gateway.EventVoiceConnection, map[string]any{"state": "connected", "provider": "openai"})
		}
	}
	if result, err := Run(context.Background(), recovered, Input{PCM: tone(320), SampleRate: 16000}, options, nil); err != nil || result.EndReason != EndSettled {
		t.Fatalf("a reconnected frontend failed the session: end %q, err %v", result.EndReason, err)
	}

	text := newFake(0)
	go func() {
		text.push(gateway.EventVoiceConnection, map[string]any{"state": "unavailable", "provider": "openai"})
		time.Sleep(250 * time.Millisecond)
		text.push(gateway.EventTaskCompleted, task("task-direct", "completed", "done"))
	}()
	if result, err := Run(context.Background(), text, Input{Text: "fix the repo"}, options, nil); err != nil || result.CompletedText() != "done" {
		t.Fatalf("a text session failed on the unused frontend: %#v, err %v", result, err)
	}
}

func TestRunIgnoresAnInterruptionWithoutAResponseButHonoursAClear(t *testing.T) {
	malformed := newFake(16000)
	malformed.onAppend = func(count int) {
		if count == 1 {
			malformed.push(gateway.EventResponseStarted, map[string]any{"responseId": "r1"})
			malformed.push(gateway.EventAudioDelta, audioDelta("r1", 2400))
			malformed.push(gateway.EventResponseInterrupted, map[string]any{})
			malformed.push(gateway.EventAudioDone, map[string]any{"responseId": "r1"})
		}
	}
	result, err := Run(context.Background(), malformed, Input{PCM: tone(320), SampleRate: 16000}, fastOptions(), nil)
	if err != nil || len(result.Errors) == 0 {
		t.Fatalf("err %v, errors %v", err, result.Errors)
	}
	if calls := strings.Join(malformed.callList(), ","); strings.Contains(calls, "cancelled") || !strings.Contains(calls, "ended:r1") {
		t.Fatalf("a malformed interruption cancelled playback: %s", calls)
	}
	if !hasSamples(result.Recording, 2400) {
		t.Fatalf("recording lost audio: %d bytes", len(result.Recording))
	}

	cleared := newFake(16000)
	cleared.onAppend = func(count int) {
		if count == 1 {
			cleared.push(gateway.EventResponseStarted, map[string]any{"responseId": "r1"})
			cleared.push(gateway.EventAudioDelta, audioDelta("r1", 24000))
			cleared.push(gateway.EventPlaybackClear, map[string]any{"reason": "user_interruption"})
		}
	}
	result, err = Run(context.Background(), cleared, Input{PCM: tone(320), SampleRate: 16000}, fastOptions(), nil)
	if err != nil || hasSamples(result.Recording, 24000) {
		t.Fatalf("playback.clear kept the queued audio (%d bytes), err %v", len(result.Recording), err)
	}
}

func TestRunInterruptingOneResponseKeepsTheOthersAudio(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count == 1 {
			fake.push(gateway.EventResponseStarted, map[string]any{"responseId": "a"})
			fake.push(gateway.EventAudioDelta, audioDelta("a", 6000))
			fake.push(gateway.EventAudioDone, map[string]any{"responseId": "a"})
			fake.push(gateway.EventResponseStarted, map[string]any{"responseId": "b"})
			fake.push(gateway.EventAudioDelta, audioDelta("b", 6000))
			fake.push(gateway.EventAudioDelta, audioDelta("b", 6000))
			fake.push(gateway.EventResponseInterrupted, map[string]any{"responseId": "b"})
			fake.push(gateway.EventResponseStarted, map[string]any{"responseId": "c"})
			fake.push(gateway.EventAudioDelta, audioDelta("c", 2400))
			fake.push(gateway.EventAudioDone, map[string]any{"responseId": "c"})
		}
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, fastOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// A plays in full; B is cut; C follows A.
	if got := countSamples(result.Recording); got != 6000+2400 {
		t.Fatalf("recording has %d audible samples, want A (6000) and C (2400)", got)
	}
	// B never became audible, so it gets no receipts at all.
	calls := strings.Join(fake.callList(), ",")
	if !strings.Contains(calls, "ended:a") || strings.Contains(calls, ":b") || !strings.Contains(calls, "started:c") || !strings.Contains(calls, "ended:c") {
		t.Fatalf("receipts = %s", calls)
	}
}

// injectingClock is a frozen clock that, once armed, queues one event on its
// first reading: inside listen that reading falls after the tick's initial
// drain and before the settle decision.
type injectingClock struct {
	mu     sync.Mutex
	now    time.Time
	armed  bool
	inject func()
}

func (c *injectingClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.armed {
		c.armed = false
		c.inject()
	}
	return c.now
}

func (c *injectingClock) arm(now time.Time) {
	c.mu.Lock()
	c.now, c.armed = now, true
	c.mu.Unlock()
}

func TestRunRecordsAnEventQueuedWhileSettlingIsDecided(t *testing.T) {
	// The clock jumps past the quiet period and queues a transcript at the
	// next reading. Only a run whose listener had already recorded the end of
	// input (InputEnd still at the start) reached the settle decision with it;
	// a run that armed earlier is retried rather than passing on the
	// ordinary event path.
	for attempt := 0; attempt < 5; attempt++ {
		fake := newFake(16000)
		start := time.Now()
		clock := &injectingClock{now: start, inject: func() {
			fake.push(gateway.EventTranscriptFinal, map[string]any{"role": "assistant", "content": "late words"})
		}}
		options := fastOptions()
		options.Now = clock.Now
		options.ListenAfter = 2 * time.Hour
		go func() {
			for {
				fake.mu.Lock()
				sent := len(fake.appended)
				fake.mu.Unlock()
				if sent >= 2 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond)
			clock.arm(start.Add(time.Hour))
		}()
		// A frozen clock never settles a run that armed too early.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		result, err := Run(ctx, fake, Input{PCM: tone(320), SampleRate: 16000}, options, nil)
		cancel()
		if !result.InputEnd.Equal(start) {
			continue
		}
		if err != nil || result.EndReason != EndSettled {
			t.Fatalf("end %q, err %v", result.EndReason, err)
		}
		if len(result.AgentTranscripts) != 1 || result.AgentTranscripts[0].Text != "late words" {
			t.Fatalf("the transcript queued at the settle decision was dropped: %#v", result.AgentTranscripts)
		}
		return
	}
	t.Fatal("the clock never armed after the input ended")
}

func TestRunPrefersAQueuedVoiceReadyOverTheFallback(t *testing.T) {
	for range 20 {
		fake := newFake(0)
		fake.push(gateway.EventVoiceReady, map[string]any{"inputSampleRate": 24000})
		options := fastOptions()
		options.VoiceReadyWait = time.Nanosecond
		options.FallbackInputSampleRate = 16000
		result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, options, nil)
		if err != nil || result.InputSampleRate != 24000 {
			t.Fatalf("input rate %d, err %v", result.InputSampleRate, err)
		}
	}
}

func countSamples(pcm []byte) int {
	count := 0
	for i := 0; i+1 < len(pcm); i += 2 {
		if pcm[i] != 0 || pcm[i+1] != 0 {
			count++
		}
	}
	return count
}

func hasSamples(pcm []byte, samples int) bool { return countSamples(pcm) >= samples }

func TestRunSendsTheStartReceiptWhenQueuedAudioBecomesAudible(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count == 1 {
			fake.push(gateway.EventResponseStarted, map[string]any{"responseId": "a"})
			fake.push(gateway.EventAudioDelta, audioDelta("a", 4800)) // 200 ms
			fake.push(gateway.EventAudioDone, map[string]any{"responseId": "a"})
			fake.push(gateway.EventResponseStarted, map[string]any{"responseId": "b"})
			fake.push(gateway.EventAudioDelta, audioDelta("b", 2400))
			fake.push(gateway.EventAudioDone, map[string]any{"responseId": "b"})
		}
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, fastOptions(), nil)
	if err != nil || result.HeardSamples != 4800+2400 {
		t.Fatalf("heard %d samples, err %v", result.HeardSamples, err)
	}
	calls := fake.callList()
	position := map[string]int{}
	for i, call := range calls {
		position[call] = i
	}
	if _, ok := position["started:b"]; !ok || position["started:b"] < position["ended:a"] {
		t.Fatalf("B's start receipt went out before A finished playing: %v", calls)
	}
}

func TestRunStopsTheSenderBeforeReturning(t *testing.T) {
	lost := newFake(16000)
	lost.err = errors.New("closed 4003")
	lost.onAppend = func(count int) {
		if count == 1 {
			close(lost.events)
		}
	}
	if _, err := Run(context.Background(), lost, Input{PCM: tone(16000), SampleRate: 16000}, fastOptions(), nil); err == nil {
		t.Fatal("a lost session ended without an error")
	}
	lost.mu.Lock()
	sent := len(lost.appended)
	lost.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	lost.mu.Lock()
	defer lost.mu.Unlock()
	if len(lost.appended) != sent {
		t.Fatalf("the sender kept streaming after Run returned: %d chunks, then %d", sent, len(lost.appended))
	}
}

func TestRunHearsNothingWhenAudioIsClearedBeforeItPlays(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count == 4 {
			// The audio and its clear arrive together: none of it plays.
			at := time.Now()
			fake.pushAt(gateway.EventResponseStarted, map[string]any{"responseId": "r1"}, at)
			fake.pushAt(gateway.EventAudioDelta, audioDelta("r1", 24000), at)
			fake.pushAt(gateway.EventPlaybackClear, map[string]any{}, at)
		}
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(1600), SampleRate: 16000}, fastOptions(), nil)
	if err != nil || result.HeardSamples != 0 || result.FirstOutputAudio != nil {
		t.Fatalf("heard %d samples (first at %v) of a response cleared on arrival, err %v", result.HeardSamples, result.FirstOutputAudio, err)
	}
}

func TestRunEndsAtListenAfterWhileTheFrontendKeepsSending(t *testing.T) {
	fake := newFake(16000)
	stop := make(chan struct{})
	defer close(stop)
	fake.onAppend = func(count int) {
		if count != 1 {
			return
		}
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(5 * time.Millisecond):
					fake.push(gateway.EventTranscriptDelta, map[string]any{"role": "assistant", "delta": "and"})
				}
			}
		}()
	}
	options := fastOptions()
	options.ListenAfter = 200 * time.Millisecond
	began := time.Now()
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, options, nil)
	if err != nil || result.EndReason != EndListenElapsed {
		t.Fatalf("end %q, err %v", result.EndReason, err)
	}
	if elapsed := time.Since(began); elapsed > 2*time.Second {
		t.Fatalf("a busy frontend held the session open for %s", elapsed)
	}
}

func TestRunReportsTheFirstAudioThatPlayed(t *testing.T) {
	fake := newFake(16000)
	var second time.Time
	fake.onAppend = func(count int) {
		switch count {
		case 1:
			at := time.Now()
			fake.pushAt(gateway.EventResponseStarted, map[string]any{"responseId": "r1"}, at)
			fake.pushAt(gateway.EventAudioDelta, audioDelta("r1", 2400), at)
			fake.pushAt(gateway.EventPlaybackClear, map[string]any{}, at)
		case 3:
			second = time.Now()
			fake.pushAt(gateway.EventResponseStarted, map[string]any{"responseId": "r2"}, second)
			fake.pushAt(gateway.EventAudioDelta, audioDelta("r2", 2400), second)
			fake.pushAt(gateway.EventAudioDone, map[string]any{"responseId": "r2"}, second)
		}
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(1600), SampleRate: 16000}, fastOptions(), nil)
	if err != nil || result.HeardSamples != 2400 {
		t.Fatalf("heard %d samples, err %v", result.HeardSamples, err)
	}
	if result.FirstOutputAudio == nil || result.FirstOutputAudio.Before(second.Add(-time.Millisecond)) {
		t.Fatalf("first output audio %v, want the second response at %v", result.FirstOutputAudio, second)
	}
}

func TestRunRecordsTheEndWhenFrontendAudioIsUnusable(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count == 1 {
			fake.push(gateway.EventAudioDelta, audioDelta("r1", 240))
			bad := audioDelta("r1", 240)
			bad["sampleRate"] = 100_000_000
			fake.push(gateway.EventAudioDelta, bad)
		}
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(16000), SampleRate: 16000}, fastOptions(), nil)
	if err == nil {
		t.Fatal("unusable frontend audio was accepted")
	}
	if result.EndReason != EndSessionError || result.InputEnd.IsZero() || result.InputEnd.Before(result.StreamStart) {
		t.Fatalf("end %q, input end %v, stream start %v", result.EndReason, result.InputEnd, result.StreamStart)
	}
}

func TestRunFailsAfterAGatewayErrorButKeepsTheRecording(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count == 1 {
			fake.push(gateway.EventAudioDelta, audioDelta("r1", 2400))
			fake.push(gateway.EventAudioDone, map[string]any{"responseId": "r1"})
			fake.push(gateway.EventError, map[string]any{"error": map[string]any{"code": "provider_error", "message": "realtime provider failed"}})
		}
	}
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, fastOptions(), nil)
	if err == nil || !strings.Contains(err.Error(), "realtime provider failed") {
		t.Fatalf("a Gateway error left the run successful: %v", err)
	}
	if result.EndReason != EndSettled || result.HeardSamples != 2400 {
		t.Fatalf("end %q, heard %d: the session should run to its end and keep what was heard", result.EndReason, result.HeardSamples)
	}
}

func TestRunFailsWhenTheListeningLimitComesDuringAnOutage(t *testing.T) {
	fake := newFake(16000)
	fake.onAppend = func(count int) {
		if count == 1 {
			fake.push(gateway.EventVoiceConnection, map[string]any{"state": "unavailable", "provider": "openai"})
		}
	}
	options := fastOptions()
	options.ListenAfter = 200 * time.Millisecond
	options.UnavailableGrace = time.Hour
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, options, nil)
	if err == nil || !strings.Contains(err.Error(), "unavailable") || result.EndReason != EndListenElapsed {
		t.Fatalf("end %q, err %v", result.EndReason, err)
	}
}

func TestRunFailsWhenTheVoiceConnectionRecoversTooLate(t *testing.T) {
	options := fastOptions()
	options.UnavailableGrace = 150 * time.Millisecond
	for _, test := range []struct {
		name    string
		outage  time.Duration
		failure bool
	}{{"timely", 50 * time.Millisecond, false}, {"late", 300 * time.Millisecond, true}} {
		t.Run(test.name, func(t *testing.T) {
			fake := newFake(16000)
			fake.onAppend = func(count int) {
				if count == 1 {
					// Both arrive in one tick, before the outage check.
					at := time.Now()
					fake.pushAt(gateway.EventVoiceConnection, map[string]any{"state": "unavailable", "provider": "openai"}, at)
					fake.pushAt(gateway.EventVoiceConnection, map[string]any{"state": "connected", "provider": "openai"}, at.Add(test.outage))
				}
			}
			_, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, options, nil)
			if (err != nil) != test.failure {
				t.Fatalf("outage of %s: err %v", test.outage, err)
			}
		})
	}
}

func TestRunBoundsAReplyWaitByTheListeningLimit(t *testing.T) {
	fake := newFake(16000)
	fake.replyDelay = time.Minute
	go func() {
		for {
			fake.mu.Lock()
			sent := len(fake.appended)
			fake.mu.Unlock()
			if sent >= 2 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
		input := task("t1", "input_required", "")
		input["input"] = map[string]any{"id": "q1", "taskId": "t1", "prompt": "Which order?"}
		fake.push(gateway.EventTaskInputRequest, input)
	}()
	options := fastOptions()
	options.ListenAfter = 300 * time.Millisecond
	options.QuietDuration = time.Hour
	began := time.Now()
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, options, nil)
	if err != nil || result.EndReason != EndListenElapsed {
		t.Fatalf("end %q, err %v", result.EndReason, err)
	}
	if elapsed := time.Since(began); elapsed > 5*time.Second {
		t.Fatalf("a slow reply held the session for %s", elapsed)
	}
}

func TestRunUsesTheInputRateOfTheCurrentVoiceConnection(t *testing.T) {
	fake := newFake(0)
	fake.push(gateway.EventVoiceReady, map[string]any{"inputSampleRate": 16000})
	fake.push(gateway.EventVoiceConnection, map[string]any{"state": "unavailable", "provider": "openai"})
	go func() {
		time.Sleep(50 * time.Millisecond)
		fake.push(gateway.EventVoiceConnection, map[string]any{"state": "connected", "provider": "openai"})
		fake.push(gateway.EventVoiceReady, map[string]any{"inputSampleRate": 24000})
	}()
	options := fastOptions()
	options.FallbackInputSampleRate = 8000
	result, err := Run(context.Background(), fake, Input{PCM: tone(320), SampleRate: 16000}, options, nil)
	if err != nil || result.InputSampleRate != 24000 {
		t.Fatalf("input rate %d, err %v", result.InputSampleRate, err)
	}
}
