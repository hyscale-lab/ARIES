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
}

func newFake(rate int) *fakeSession {
	return &fakeSession{events: make(chan gateway.Event, 256), rate: rate}
}

func (f *fakeSession) push(typ string, payload map[string]any) {
	payload["type"] = typ
	raw, _ := json.Marshal(payload)
	f.events <- gateway.Event{Type: typ, Raw: raw, ReceivedAt: time.Now()}
}

func (f *fakeSession) record(call string) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
}

func (f *fakeSession) Events() <-chan gateway.Event { return f.events }
func (f *fakeSession) Err() error                   { return f.err }
func (f *fakeSession) InputSampleRate() int         { return f.rate }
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
func (f *fakeSession) RespondInput(_ context.Context, task, input string, action gateway.InputAction, _ string) (json.RawMessage, error) {
	f.record("input:" + task + ":" + input + ":" + string(action))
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
	started := time.Now()
	result, err := Run(context.Background(), fake, Input{PCM: input, SampleRate: 16000}, fastOptions(), func(gateway.Event) { sunk++ })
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
	if result.Ended.Sub(result.InputEnd) < 300*time.Millisecond {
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
