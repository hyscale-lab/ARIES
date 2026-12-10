//go:build integration

package grpc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/testutil/grpcexec"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/deployment/docker"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDockerExecStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	const image = "docker.io/library/debian:12-slim@sha256:abd67ffcfa541b485a3dff59865ab629aa048a6c613e639d36e7456b0b229241"
	backend, grant := dockerFixture(t, ctx, image)
	borrowed, err := target.New(ctx, grant, backend)
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, Options{})
	endpoint, err := manager.StartTarget(ctx, borrowed)
	if err != nil {
		t.Fatal(err)
	}
	defer stop(t, manager)
	client := dial(t, endpoint)
	start := func(ctx context.Context, script string, pty bool) pb.Sandbox_ExecClient {
		t.Helper()
		s, err := client.Exec(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Send(&pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{Script: script, Pty: pty}}}); err != nil {
			t.Fatal(err)
		}
		e, err := s.Recv()
		if err != nil || e.GetAccepted() == nil || e.GetAccepted().SupportsInterrupt {
			t.Fatalf("accept: %v %v", e, err)
		}
		return s
	}
	a := start(ctx, `echo ready; cat; echo EOF; while ! test -f release; do sleep .05; done; echo diagnostic >&2; exit 23`, false)
	output := func(s pb.Sandbox_ExecClient, source pb.OutputSource, want string) {
		t.Helper()
		var buf strings.Builder
		for buf.Len() < len(want) {
			e, err := s.Recv()
			if err != nil || e.GetOutput().GetSource() != source {
				t.Fatalf("output: %v %v", e, err)
			}
			buf.Write(e.GetOutput().Data)
		}
		if buf.String() != want {
			t.Fatalf("output %q, want %q", buf.String(), want)
		}
	}
	output(a, pb.OutputSource_OUTPUT_SOURCE_STDOUT, "ready\n")
	child, abandon := context.WithCancel(ctx)
	other := start(child, "echo live; read -r line", false)
	output(other, pb.OutputSource_OUTPUT_SOURCE_STDOUT, "live\n")
	abandon()
	if _, err := other.Recv(); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	b, err := grpcexec.Run(ctx, client, &pb.Start{Script: "echo B; exit 7"})
	if err != nil || b.GetExitCode() != 7 || string(b.Stdout) != "B\n" {
		t.Fatal(b, err)
	}
	if err := a.Send(&pb.ExecInput{Part: &pb.ExecInput_Stdin{Stdin: &pb.Stdin{Data: []byte("live\n")}}}); err != nil {
		t.Fatal(err)
	}
	output(a, pb.OutputSource_OUTPUT_SOURCE_STDOUT, "live\n")
	for range 2 {
		if err := a.Send(&pb.ExecInput{Part: &pb.ExecInput_CloseStdin{CloseStdin: &pb.CloseStdin{}}}); err != nil {
			t.Fatal(err)
		}
	}
	output(a, pb.OutputSource_OUTPUT_SOURCE_STDOUT, "EOF\n")
	if err := a.Send(&pb.ExecInput{Part: &pb.ExecInput_Interrupt{Interrupt: &pb.Interrupt{}}}); err != nil {
		t.Fatal(err)
	}
	e, err := a.Recv()
	if err != nil || e.GetInterruptUnsupported() == nil {
		t.Fatal(e, err)
	}
	b, err = grpcexec.Run(ctx, client, &pb.Start{Script: "touch release"})
	if err != nil || b.GetExitCode() != 0 {
		t.Fatal(b, err)
	}
	output(a, pb.OutputSource_OUTPUT_SOURCE_STDERR, "diagnostic\n")
	finish := func(s pb.Sandbox_ExecClient, want int32) {
		t.Helper()
		e, err := s.Recv()
		if err != nil || e.GetFinished() == nil || e.GetFinished().ExitCode != want {
			t.Fatal(e, err)
		}
		if _, err = s.Recv(); err != io.EOF {
			t.Fatal(err)
		}
	}
	finish(a, 23)
	terminal := start(ctx, `test -t 0 && test -t 1 && test -t 2 || exit 1; stty -echo; echo ready; read -r line; echo "$line" >&2`, true)
	output(terminal, pb.OutputSource_OUTPUT_SOURCE_TERMINAL, "ready\r\n")
	if err := terminal.Send(&pb.ExecInput{Part: &pb.ExecInput_Stdin{Stdin: &pb.Stdin{Data: []byte("interactive\n")}}}); err != nil {
		t.Fatal(err)
	}
	if err := terminal.CloseSend(); err != nil {
		t.Fatal(err)
	}
	output(terminal, pb.OutputSource_OUTPUT_SOURCE_TERMINAL, "interactive\r\n")
	finish(terminal, 0)
	invalid := start(ctx, "read -r line", true)
	if err := invalid.Send(&pb.ExecInput{Part: &pb.ExecInput_CloseStdin{CloseStdin: &pb.CloseStdin{}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := invalid.Recv(); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	// The native output limit is a backend error, even after output was sent.
	failed := start(ctx, "head -c 16777217 /dev/zero", false)
	for {
		event, err := failed.Recv()
		if status.Code(err) == codes.Internal {
			break
		}
		if err != nil || event.GetOutput() == nil {
			t.Fatalf("backend failure produced %T, %v", event.GetPart(), err)
		}
	}
}

func TestDockerTaskUserFileRPCs(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	const image = "docker.io/library/busybox:1.37.0-musl@sha256:222ad6d973c0d198014546a65cd02c5fdedcc172123c5b4c2bf0af636550bd94"
	backend, grant := dockerFixture(t, ctx, image)
	result, err := backend.Exec(ctx, grant.RuntimeID, core.Command{Path: "/bin/sh", Args: []string{"-ec", `
printf 'first\nsecond\n' >/dev/shm/visible
chown 65532:65532 /dev/shm/visible
mkdir /dev/shm/child
ln -s /dev/shm/child /work/link
echo untouched >/work/visible
mkdir -m 700 /dev/shm/private
echo secret >/dev/shm/private/file
dd if=/dev/zero of=/dev/shm/large bs=1M count=17 2>/dev/null
printf '\nend\n' >>/dev/shm/large
chown 65532:65532 /work`}})
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("fixture: %+v, %v", result, err)
	}
	grant.ExecUser = "65532:65532"
	borrowed, err := target.NewTaskUserReads(ctx, grant, backend)
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, Options{SandboxID: grant.SandboxID})
	endpoint, err := manager.StartTarget(ctx, borrowed)
	if err != nil {
		t.Fatal(err)
	}
	client := dial(t, endpoint)
	stat, err := client.Stat(ctx, &pb.StatRequest{Path: "/dev/shm/visible"})
	if err != nil || stat.GetSize() != 13 {
		t.Fatalf("mounted stat: %v, %v", stat, err)
	}
	content, header, err := readFile(client, &pb.ReadFileRequest{Path: "/dev/shm/visible", MaxBytes: 5})
	if err != nil || !header.GetTruncated() || string(content) != "first" {
		t.Fatalf("mounted read: %q, %v, %v", content, header, err)
	}
	lines, summary, err := readWindow(client, &pb.ReadLinesRequest{Path: "/dev/shm/large", FirstLine: 2, MaxLines: 1})
	if err != nil || string(lines) != "end\n" || summary.GetTotalLines() != 2 {
		t.Fatalf("large line window: %q, %v, %v", lines, summary, err)
	}
	const private = "/dev/shm/private/file"
	if _, err := client.Stat(ctx, &pb.StatRequest{Path: private}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("private stat: %v", err)
	}
	if _, _, err := readFile(client, &pb.ReadFileRequest{Path: private}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("private read: %v", err)
	}
	if _, _, err := readWindow(client, &pb.ReadLinesRequest{Path: private, FirstLine: 1, MaxLines: 1}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("private lines: %v", err)
	}
	if _, err := client.Stat(ctx, &pb.StatRequest{Path: "/dev/shm/private/../visible"}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("stat traversed a private directory: %v", err)
	}
	if _, err := writeFile(client, "/work/file", 3, []byte("old")); err != nil {
		t.Fatal(err)
	}
	if _, err := writeFile(client, "/work/file", 4, []byte("bad")); err == nil {
		t.Fatal("short replacement succeeded")
	}
	if data, _, err := readFile(client, &pb.ReadFileRequest{Path: "/work/file"}); err != nil || string(data) != "old" {
		t.Fatalf("failed replacement changed file: %q, %v", data, err)
	}
	const mounted = "/work/link/../visible"
	replacement := bytes.Repeat([]byte("abcd"), 5<<20)
	if _, err := writeFile(client, mounted, int64(len(replacement)), replacement); err != nil {
		t.Fatal(err)
	}
	if stat, err := client.Stat(ctx, &pb.StatRequest{Path: mounted}); err != nil || stat.GetSize() != int64(len(replacement)) {
		t.Fatalf("mounted stat after replacement: %v, %v", stat, err)
	}
	if data, _, err := readFile(client, &pb.ReadFileRequest{Path: mounted}); err != nil || !bytes.Equal(data, replacement) {
		t.Fatalf("mounted replacement: %d bytes, %v", len(data), err)
	}
	if data, _, err := readFile(client, &pb.ReadFileRequest{Path: "/work/visible"}); err != nil || string(data) != "untouched\n" {
		t.Fatalf("lexical target changed: %q, %v", data, err)
	}
	borrowed.Revoke()
	stop(t, manager)
	records := readToolCalls(t, endpoint.LogPaths[0])
	want := []string{"stat", "read", "read", "stat", "read", "read", "stat", "write", "write", "read", "write", "stat", "read", "read"}
	if len(records) != len(want) {
		t.Fatalf("got %d audit records, want %d", len(records), len(want))
	}
	for i, class := range want {
		if records[i]["operation_class"] != class {
			t.Fatalf("audit record %d: %v", i, records[i])
		}
	}
}

func dockerFixture(t *testing.T, ctx context.Context, image string) (*docker.Manager, core.BridgeTarget) {
	t.Helper()
	backend, err := docker.New(docker.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backend.Close() })
	name := fmt.Sprintf("aries-grpc-stream-%d", time.Now().UnixNano())
	grant := core.BridgeTarget{SandboxID: name, RunID: "grpc-stream", TaskID: "exec", Backend: "docker", Workdir: "/work"}
	grant.RuntimeID, err = backend.Create(ctx, deployment.Request{
		Name: name, Image: image, Init: true, Entrypoint: []string{"sleep"}, Args: []string{"120"}, Workdir: grant.Workdir,
		Placement: core.RuntimePlacement{AttachmentID: "none"},
		Labels:    map[string]string{"aries.managed": "true", "aries.kind": "task-container", "aries.component": "sandbox", "aries.run": grant.RunID, "aries.task": grant.TaskID},
	})
	if grant.RuntimeID != "" {
		t.Cleanup(func() {
			cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := backend.Stop(cleanup, grant.RuntimeID); err != nil {
				t.Error(err)
			}
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.Start(ctx, grant.RuntimeID); err != nil {
		t.Fatal(err)
	}
	return backend, grant
}
