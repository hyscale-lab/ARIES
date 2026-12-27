//go:build integration

package grpc

import (
	"context"
	"fmt"
	"io"
	"strings"
	"syscall"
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
	backend, err := docker.New(docker.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	name := fmt.Sprintf("aries-grpc-stream-%d", time.Now().UnixNano())
	grant := core.BridgeTarget{SandboxID: name, RunID: "grpc-stream", TaskID: "exec", Backend: "docker", Workdir: "/work"}
	grant.RuntimeID, err = backend.Create(ctx, deployment.Request{
		Name: name, Image: image, Init: true, Entrypoint: []string{"sleep"}, Args: []string{"120"}, Workdir: grant.Workdir,
		Placement: core.RuntimePlacement{AttachmentID: "none"},
		Labels:    map[string]string{"aries.managed": "true", "aries.kind": "task-container", "aries.component": "sandbox", "aries.run": grant.RunID, "aries.task": grant.TaskID},
	})
	if grant.RuntimeID != "" {
		defer func() {
			if err := backend.Stop(t.Context(), grant.RuntimeID); err != nil {
				t.Error(err)
			}
		}()
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.Start(ctx, grant.RuntimeID); err != nil {
		t.Fatal(err)
	}
	t.Run("guest homes", func(t *testing.T) {
		for user, want := range map[string]string{"": "/root/marker", "33:33": "/var/www/marker"} {
			d := grant
			d.ExecUser = user
			g, err := target.New(ctx, d, backend)
			if err != nil {
				t.Fatal(err)
			}
			identity := g.GuestIdentity(ctx)
			g.Revoke()
			if got, ok := identity.ResolvePath("marker"); !ok || got != want {
				t.Errorf("user %q: got %q, want %q", user, got, want)
			}
		}
	})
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
	// Run half-closes at once, as the Hermes plugin did. The command then
	// reads the end of its input, and a child that a signal stops gives the
	// exit code of the runtime.
	c, err := grpcexec.Run(ctx, client, &pb.Start{Script: "cat"})
	if err != nil || c.GetExitCode() != 0 || len(c.Stdout) != 0 {
		t.Fatal(c, err)
	}
	if k, err := grpcexec.Run(ctx, client, &pb.Start{Script: "kill -9 $$"}); err != nil || k.GetExitCode() != 128+int32(syscall.SIGKILL) {
		t.Fatal(k, err)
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
