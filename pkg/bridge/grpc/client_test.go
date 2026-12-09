package grpc

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hyscale-lab/aries/internal/testutil/grpcexec"
	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The generated stub sends the script, input, and login flag to the live bridge.
func TestStubRunsThroughTheBridge(t *testing.T) {
	executor := newFakeExecutor(nil)
	executor.exitCode, executor.stdout, executor.stderr = 7, []byte("out"), []byte("err")
	_, client, _ := startBridge(t, executor, Options{})
	for _, login := range []bool{false, true} {
		response, err := grpcexec.Run(context.Background(), client, &sandboxv1.Start{Script: "echo hi", InitialStdin: []byte("piped"), Login: login})
		if err != nil || response.GetExitCode() != 7 || string(response.Stdout) != "out" || string(response.Stderr) != "err" {
			t.Fatalf("Exec(login=%t) = %v, %v", login, response, err)
		}
	}
	commands, stdins, _ := executor.snapshot()
	if len(commands) != 2 || strings.Join(commands[0].Args, " ") != "-c echo hi" || strings.Join(commands[1].Args, " ") != "-l -c echo hi" || len(stdins) != 2 || string(stdins[0]) != "piped" || string(stdins[1]) != "piped" {
		t.Fatalf("commands = %#v, stdin = %q", commands, stdins)
	}
}

// A stopped bridge cannot let a new call reach the sandbox.
func TestStubReportsRevocation(t *testing.T) {
	executor := newFakeExecutor(nil)
	manager, client, _ := startBridge(t, executor, Options{})
	stop(t, manager)
	if _, err := grpcexec.Run(context.Background(), client, &sandboxv1.Start{Script: "true"}); err == nil {
		t.Fatal("a stopped bridge accepted an RPC")
	}
	if commands, _, _ := executor.snapshot(); len(commands) != 0 {
		t.Fatal("a call after revocation reached the sandbox")
	}
}

// A sandbox failure keeps its reason and does not report a completed command.
func TestStubReportsAnExecThatDidNotComplete(t *testing.T) {
	executor := newFakeExecutor(nil)
	executor.execErr = errors.New("backend failed in test")
	_, client, _ := startBridge(t, executor, Options{})
	response, err := grpcexec.Run(context.Background(), client, &sandboxv1.Start{Script: "true"})
	if status.Code(err) != codes.Internal || response.Finished != nil {
		t.Fatalf("Exec = %v, %v", response, err)
	}
}

// File procedures preserve binary content and report exact stream metadata.
func TestStubFileModesRoundTripBytes(t *testing.T) {
	executor := newFakeExecutor(fstest.MapFS{})
	_, client, _ := startBridge(t, executor, Options{})
	binary := []byte("a\x00b\nline two\n\xff")
	written, err := writeFile(client, "/app/f", int64(len(binary)), binary)
	if err != nil || written.GetBytesWritten() != int64(len(binary)) || !written.GetCreated() {
		t.Fatalf("WriteFile = %v, %v", written, err)
	}
	content, header, err := readFile(client, &sandboxv1.ReadFileRequest{Path: "/app/f"})
	if err != nil || !bytes.Equal(content, binary) || header.GetSize() != int64(len(binary)) || header.GetTruncated() {
		t.Fatalf("ReadFile = %q, %v, %v", content, header, err)
	}
	part, header, err := readFile(client, &sandboxv1.ReadFileRequest{Path: "/app/f", MaxBytes: 2})
	if err != nil || !bytes.Equal(part, binary[:2]) || !header.GetTruncated() {
		t.Fatalf("bounded ReadFile = %q, %v, %v", part, header, err)
	}
	lines, summary, err := readWindow(client, &sandboxv1.ReadLinesRequest{Path: "/app/f", FirstLine: 2, MaxLines: 1, MaxLineBytes: 4})
	if err != nil || string(lines) != "line\n" || summary.GetTotalLines() != 2 || summary.GetMore() {
		t.Fatalf("ReadLines = %q, %v, %v", lines, summary, err)
	}
	if _, _, err := readFile(client, &sandboxv1.ReadFileRequest{Path: "/app/none"}); status.Code(err) != codes.NotFound {
		t.Fatalf("missing file status = %v", err)
	}
}

func TestExecRefusesInvalidInput(t *testing.T) {
	start := &sandboxv1.ExecInput{Part: &sandboxv1.ExecInput_Start{Start: &sandboxv1.Start{Script: "cat"}}}
	closeInput := &sandboxv1.ExecInput{Part: &sandboxv1.ExecInput_CloseStdin{CloseStdin: &sandboxv1.CloseStdin{}}}
	data := func(size int) *sandboxv1.ExecInput {
		return &sandboxv1.ExecInput{Part: &sandboxv1.ExecInput_Stdin{Stdin: &sandboxv1.Stdin{Data: make([]byte, size)}}}
	}
	for _, tc := range []struct {
		name     string
		messages []*sandboxv1.ExecInput
		want     codes.Code
		accepted bool
	}{
		{"no start", nil, codes.InvalidArgument, false}, {"first is not start", []*sandboxv1.ExecInput{closeInput}, codes.InvalidArgument, false},
		{"unsupported PTY", []*sandboxv1.ExecInput{{Part: &sandboxv1.ExecInput_Start{Start: &sandboxv1.Start{Pty: true}}}}, codes.FailedPrecondition, false},
		{"duplicate start", []*sandboxv1.ExecInput{start, start}, codes.InvalidArgument, true}, {"stdin after EOF", []*sandboxv1.ExecInput{start, closeInput, data(1)}, codes.InvalidArgument, true},
		{"large chunk", []*sandboxv1.ExecInput{start, data(chunkBytes + 1)}, codes.ResourceExhausted, true},
		{"cumulative input", []*sandboxv1.ExecInput{{Part: &sandboxv1.ExecInput_Start{Start: &sandboxv1.Start{InitialStdin: make([]byte, 16<<20)}}}, data(1)}, codes.ResourceExhausted, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := newFakeExecutor(nil)
			executor.block = true
			_, client, _ := startBridge(t, executor, Options{OmitRawLog: true})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			stream, err := client.Exec(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, msg := range tc.messages {
				if err := stream.Send(msg); err != nil {
					t.Fatal(err)
				}
			}
			if err := stream.CloseSend(); err != nil {
				t.Fatal(err)
			}
			if tc.accepted {
				event, err := stream.Recv()
				if err != nil || event.GetAccepted() == nil {
					t.Fatal(event, err)
				}
			}
			event, err := stream.Recv()
			if status.Code(err) != tc.want {
				t.Fatalf("got %v, %v", event, err)
			}
		})
	}
}

func TestRevocationReleasesBlockedOutputAndOpenInput(t *testing.T) {
	executor := newFakeExecutor(nil)
	executor.stdout = bytes.Repeat([]byte("x"), defaultOutputLimit)
	manager, client, endpoint := startBridge(t, executor, Options{})
	s, err := client.Exec(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Send(&sandboxv1.ExecInput{Part: &sandboxv1.ExecInput_Start{Start: &sandboxv1.Start{Script: "large output"}}}); err != nil {
		t.Fatal(err)
	}
	if err = s.Send(&sandboxv1.ExecInput{Part: &sandboxv1.ExecInput_CloseStdin{CloseStdin: &sandboxv1.CloseStdin{}}}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"accepted", "output"} {
		e, err := s.Recv()
		if err != nil || kind == "accepted" && e.GetAccepted() == nil || kind == "output" && e.GetOutput() == nil {
			t.Fatal(e, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := manager.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	records := readToolCalls(t, endpoint.LogPaths[0])
	if len(records) != 1 || records[0]["status"] != "canceled" || records[0]["exit_code"] != float64(-1) {
		t.Fatal(records)
	}
}
