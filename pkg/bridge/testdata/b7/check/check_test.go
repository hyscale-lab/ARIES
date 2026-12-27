package check

import (
	"context"
	"errors"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// helperStarters is the number of procedure and mode pairs that start the helper.
const helperStarters = 10

// The number of the api calls in each class.
const (
	comparedCalls    = 27
	emptyCalls       = 2
	requestCalls     = 15
	unsupportedCalls = 1
)
const (
	// headerRows is the number of lines before the first row of a table.
	headerRows = 2
	tableMode  = 0o644
)

func TestWriteBarrier(t *testing.T) {
	dir := t.TempDir()
	run := func(script string) error {
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-ec", script)
		cmd.Dir = dir
		return cmd.Run()
	}
	if err := run(`printf abcdef >data; chmod 0640 data; ln data alias; stat -c %i data >original-inode; touch .aries-tmp-test`); err != nil {
		t.Fatal(err)
	}
	if run(Durable) == nil {
		t.Fatal("accepted residual staging")
	}
	const pause = 200 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), pause)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-ec", WaitForRemoval)
	cmd.Dir = dir
	if cmd.Run() == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatal("passed before removal")
	}
	if err := run("rm .aries-tmp-test; " + WaitForRemoval + "\n" + Durable); err != nil {
		t.Fatal(err)
	}
	if err := run("rm data; cp -p alias data"); err != nil {
		t.Fatal(err)
	}
	if run(Durable) == nil {
		t.Fatal("accepted replacement inode")
	}
}

func TestMatrix(t *testing.T) {
	const routeCount = 20
	routes := Cases("routes")
	if len(routes) != routeCount {
		t.Fatal(len(routes))
	}
	seen := map[string]bool{}
	transfer := map[string]bool{"/aries.sandbox.v1.FileTransfer/ReadFile": true, "/aries.sandbox.v1.FileTransfer/WriteFiles": true, "/aries.sandbox.v1.FileTransfer/Compose": true}
	for _, x := range Cases("api") {
		x.Messages(nil)
		seen[x.Operation] = true
	}
	for _, x := range routes {
		delete(transfer, x.Route)
		if !seen[x.Operation] {
			t.Fatal(x.Operation)
		}
	}
	if len(transfer) != 0 {
		t.Fatal("missing literal transfer routes", transfer)
	}
	// The refusal group covers each pair that starts the helper, and only that.
	starters := map[string]bool{}
	for _, x := range Cases("refused") {
		starters[x.Operation+x.Mode] = true
		if x.Refusal != "guest-placement" || x.Record() != "rejected" {
			t.Fatal(x.ID, x.Refusal, x.Record())
		}
	}
	if len(starters) != helperStarters {
		t.Fatal(len(starters))
	}
	for _, group := range []string{"api", "nonroot", "relative", "setpriv", "place"} {
		for _, x := range Cases(group) {
			x.Messages(map[string]string{"watcher": "id"})
			if x.Class == "" {
				t.Fatal(x.ID, "has no class")
			}
			record := x.Record()
			switch x.Want {
			case codes.OK:
				// An executed call is complete, open, refused in a mode, or exact in text.
				if record != "completed" || x.Refusal != "" || x.Open || x.Text != "" {
					t.Fatal(x.ID, record)
				}
			case codes.Canceled:
				if record != "canceled" || !x.Open {
					t.Fatal(x.ID, record)
				}
			case codes.Unimplemented:
				// A refusal has a detail with its mode, or an exact message.
				if record != x.record() || (x.Refusal == "") != (x.Text != "") {
					t.Fatal(x.ID, record, x.Refusal, x.Text)
				}
			case codes.PermissionDenied:
				if record != "rejected" {
					t.Fatal(x.ID, record)
				}
			default:
				// A sandbox failure takes the class of its handler. The offline
				// harness compares each one with the candidate.
				if record != "failed" && record != "rejected" {
					t.Fatal(x.ID, record)
				}
			}
			// Each pair that the refusal group refuses executes in the api group.
			if group == "api" && x.Want != codes.Unimplemented {
				delete(starters, x.Operation+x.Mode)
			}
		}
	}
	if len(starters) != 0 {
		t.Fatal("api does not execute each helper starter", starters)
	}
}

// record is the expectation of TestMatrix for a refusal that is not OK. The
// transfer handlers mark their record as failed before they report a refusal.
func (x Case) record() string {
	if x.Refusal == "virtual-file" {
		return "failed"
	}
	return "rejected"
}

func TestRefusal(t *testing.T) {
	x := Case{Operation: "Start", Mode: "pipes"}
	st := status.New(codes.Unimplemented, "backend kubernetes does not support Start in mode pipes")
	if x.Refused(st.Err()) {
		t.Fatal("accepted missing route")
	}
	for _, backend := range []string{"docker", "kubernetes"} {
		s, err := st.WithDetails(&errdetails.ErrorInfo{Domain: "aries.sandbox.v1", Reason: "UNSUPPORTED", Metadata: map[string]string{"operation": "Start", "mode": "pipes", "backend": backend}})
		if err != nil || x.Refused(s.Err()) != (backend == "kubernetes") {
			t.Fatal(backend, err)
		}
	}
}
func TestResult(t *testing.T) {
	x := Case{ID: "c", Operation: "Start", Mode: "pty", Refusal: "guest-placement", Want: codes.Unimplemented}
	detail := func(mode string) error {
		suffix := ""
		if mode != "" {
			suffix = " in mode " + mode
		}
		s, err := status.New(codes.Unimplemented, "backend kubernetes does not support Start"+suffix).WithDetails(&errdetails.ErrorInfo{Domain: "aries.sandbox.v1", Reason: "UNSUPPORTED", Metadata: map[string]string{"operation": "Start", "mode": mode, "backend": "kubernetes"}})
		if err != nil {
			t.Fatal(err)
		}
		return s.Err()
	}
	// A refusal with a concurrent mode is complete only with that mode.
	if x.Result(detail(""), nil, nil) == nil || x.Result(detail("pty"), nil, nil) == nil {
		t.Fatal("accepted a status without the refusal mode")
	}
	if err := x.Result(detail("pty,guest-placement"), nil, nil); err != nil || x.Record() != "rejected" {
		t.Fatal("refused the exact refusal", err)
	}
	x.Want, x.Refusal, x.Text = codes.NotFound, "", "process not found"
	if x.Result(status.Error(codes.NotFound, "process not found"), nil, nil) != nil || x.Record() != "rejected" {
		t.Fatal("control record", x.Record())
	}
	x.Operation, x.Text = "Stat", "no such file"
	if x.Result(status.Error(codes.NotFound, "process not found"), nil, nil) == nil || x.Record() != "failed" {
		t.Fatal("accepted a wrong message", x.Record())
	}
	x.Want, x.Text = codes.OK, ""
	if x.Result(nil, nil, nil) != nil || x.Result(status.Error(codes.NotFound, "no such file"), nil, nil) == nil || x.Record() != "completed" {
		t.Fatal("accepted a failed call as completed")
	}
	plain := Case{Operation: "Connect", Mode: "pipes", Want: codes.Unimplemented, Text: "missing process selector"}
	if plain.Result(status.Error(codes.Unimplemented, "missing process selector"), nil, nil) != nil || plain.Result(detail("pipes"), nil, nil) == nil {
		t.Fatal("a plain refusal carries no detail")
	}
	if plain.Result(status.Error(codes.Unimplemented, "another message"), nil, nil) == nil {
		t.Fatal("accepted a message that differs")
	}
}

// comparesResult reports whether a call of the class Compared has a part that
// a wrong result can fail: a message, a field of the reply with a value, an
// exit record, or a side effect.
func comparesResult(x Case) bool {
	if x.Text != "" || x.Side != "" || x.Operation == "Start" && x.Want == codes.OK {
		return true
	}
	for _, want := range x.Fields {
		if want != absent {
			return true
		}
	}
	return false
}

func TestClasses(t *testing.T) {
	// Each api call is in exactly one of the four classes.
	counts := map[string]int{}
	for _, x := range Cases("api") {
		switch x.Class {
		case Compared:
			if x.Want == codes.Unimplemented || !comparesResult(x) {
				t.Fatal(x.ID, "compares its status only")
			}
		case Empty:
			// The reply is empty, and that is the comparison. The class says
			// where the reply with content is compared.
			if x.Want != codes.OK || x.Text != "" || x.Side != "" || x.Content == "" || x.Fields == nil {
				t.Fatal(x.ID, "is not a call with an empty reply")
			}
			for _, want := range x.Fields {
				if want != absent {
					t.Fatal(x.ID, "compares a value", want)
				}
			}
		case Request:
			// Nothing runs, so there is no reply and no side effect.
			if x.Fields != nil || x.Side != "" || x.Record() != "rejected" || x.Want == codes.OK {
				t.Fatal(x.ID, x.Record())
			}
		case Unsupported:
			if x.Want != codes.Unimplemented || x.Refusal == "" {
				t.Fatal(x.ID)
			}
		}
		counts[x.Class]++
	}
	if counts[Compared] != comparedCalls || counts[Empty] != emptyCalls || counts[Request] != requestCalls || counts[Unsupported] != unsupportedCalls {
		t.Fatal(counts)
	}
	for _, group := range []string{"refused", "nonroot", "relative"} {
		for _, x := range Cases(group) {
			if x.Class != Unsupported {
				t.Fatal(x.ID, x.Class)
			}
		}
	}
}

// reply builds a message of the output type of the case from JSON.
func reply(t *testing.T, x Case, frame string) protoreflect.Message {
	t.Helper()
	m := dynamicpb.NewMessage(x.Method.Output())
	if err := protojson.Unmarshal([]byte(frame), m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestComparedReply(t *testing.T) {
	cases := map[string]Case{}
	for _, x := range Cases("api") {
		cases[x.ID] = x
	}
	// A reply of the candidate passes, and a wrong value fails.
	for _, row := range []struct {
		id, good, bad string
	}{
		{"api-List-1", `{}`, `{"processes":[{"pid":7}]}`},
		{"api-Connect-2", "{\"event\":{\"start\":{\"pid\":7}}}\n{\"event\":{\"end\":{\"exitCode\":0,\"exited\":true}}}", `{"event":{"start":{"pid":7}}}`},
		{"api-Stat-18", `{"entry":{"name":"data","path":"/work/data","type":1,"size":"6","mode":416}}`, `{"entry":{"name":"data","path":"/work/data","type":1,"size":"7","mode":416}}`},
		{"api-CreateWatcher-26", `{"watcher_id":"abc"}`, `{"watcher_id":""}`},
		// A chunk is bytes: JSON carries it as base64.
		{"api-ReadFile-32", "{\"header\":{\"size\":\"6\"}}\n{\"chunk\":\"YWJjZGVm\"}", `{"header":{"size":"6"}}`},
		{"api-GetWatcherEvents-28", `{}`, `{"events":[{"name":"x"}]}`},
		// A List with one live process: the process number is the one of the
		// Start that the probe kept.
		{"api-List-44", `{"processes":[{"pid":7,"tag":"live","config":{"cmd":"/bin/cat"}}]}`, `{"processes":[{"pid":8,"tag":"live","config":{"cmd":"/bin/cat"}}]}`},
	} {
		x := cases[row.id]
		var good []protoreflect.Message
		for _, frame := range strings.Split(row.good, "\n") {
			good = append(good, reply(t, x, frame))
		}
		want := map[string]string(nil)
		if row.id == "api-List-44" {
			want = map[string]string{"pid": "7"}
		}
		if err := x.Result(nil, good, want); err != nil {
			t.Fatal(row.id, err)
		}
		if err := x.Result(nil, []protoreflect.Message{reply(t, x, row.bad)}, want); err == nil {
			t.Fatal(row.id, "accepted a wrong reply")
		}
	}
	// A case keeps a part of its reply for a later case.
	if kept := cases["api-Start-43"].Kept([]protoreflect.Message{reply(t, cases["api-Start-43"], `{"event":{"start":{"pid":7}}}`)}); len(kept) != 1 || kept["pid"] != "7" {
		t.Fatal("the Start did not keep its process number", kept)
	}
	if kept := cases["api-CreateWatcher-26"].Kept([]protoreflect.Message{reply(t, cases["api-CreateWatcher-26"], `{"watcher_id":"abc"}`)}); len(kept) != 1 || kept["watcher"] != "abc" {
		t.Fatal("CreateWatcher did not keep its ID", kept)
	}
	// A message of the sandbox has the path that the helper tried. The path
	// has the home of the grant, or the directory of the fixture.
	for _, row := range []struct {
		id, good, bad string
	}{
		{"api-Stat-22", "lstat " + Home + "/identity-marker: no such file or directory", "lstat /identity-marker: no such file or directory"},
		{"api-WatchDir-25", "stat " + Home + "/relative: no such file or directory", "stat /relative: no such file or directory"},
		{"api-Compose-39", "lstat " + Root + "/c1: no such file or directory", "lstat " + Root + "/missing: no such file or directory"},
	} {
		x := cases[row.id]
		if x.Result(status.Error(codes.NotFound, row.good), nil, nil) != nil || x.Result(status.Error(codes.NotFound, row.bad), nil, nil) == nil {
			t.Fatal(row.id, "the message with the path")
		}
	}
	// A watch stream opens with its start event, an empty message. A keepalive
	// first is not a start.
	x := cases["api-WatchDir-23"]
	canceled := status.Error(codes.Canceled, "context canceled")
	if x.Result(canceled, []protoreflect.Message{reply(t, x, `{"start":{}}`)}, nil) != nil || x.Result(canceled, []protoreflect.Message{reply(t, x, `{"keepalive":{}}`)}, nil) == nil {
		t.Fatal("the start event of a watch stream")
	}
	// A stream of the api group: the start event, then the exit. The end of a
	// process that exits with one fails.
	x = cases["api-Start-0"]
	started := []protoreflect.Message{reply(t, x, `{"event":{"start":{"pid":7}}}`)}
	end := x.Result(nil, append(started, reply(t, x, `{"event":{"end":{"exitCode":0,"exited":true,"status":"exit status 0"}}}`)), nil)
	if end != nil || x.Result(nil, append(started, reply(t, x, `{"event":{"end":{"exitCode":1,"exited":true}}}`)), nil) == nil {
		t.Fatal("start and end", end)
	}
	// A path that the schema does not have is an error, not a match.
	x.Fields = map[string]string{"event.nope": "1"}
	if x.Result(nil, started, nil) == nil {
		t.Fatal("accepted a path that the schema does not have")
	}
}

func TestTable(t *testing.T) {
	// Table has one row for each call of the api group, with its class.
	rows := strings.Count(Table("api"), "\n")
	if want := len(Cases("api")) + headerRows; rows != want {
		t.Fatal(rows, want)
	}
	// The handoff of the operator is the table. K4_TABLE names its file.
	if file := os.Getenv("K4_TABLE"); file != "" {
		if err := os.WriteFile(file, []byte(Table("api")), tableMode); err != nil {
			t.Fatal(err)
		}
	}
}
