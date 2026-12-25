package target

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/core"
)

type backendStub struct {
	command       core.Command
	id            string
	validationErr error
	validated     []core.BridgeTarget
	calls         int
	path          string
	user          string
}

func (b *backendStub) ValidateBridgeTarget(_ context.Context, d core.BridgeTarget) error {
	b.validated = append(b.validated, d)
	return b.validationErr
}
func (b *backendStub) ExecStream(_ context.Context, id string, c core.Command, in io.Reader, out, stderr io.Writer) (core.CommandResult, error) {
	b.calls++
	b.id = id
	b.command = c
	if in != nil {
		_, _ = io.Copy(out, in)
	}
	return core.CommandResult{ExitCode: 7}, nil
}
func (b *backendStub) StatFile(_ context.Context, id, path string) (fs.FileInfo, error) {
	b.calls++
	b.id, b.path = id, path
	return nil, nil
}
func (b *backendStub) OpenFile(_ context.Context, id, path string) (io.ReadCloser, fs.FileInfo, error) {
	b.calls++
	b.id, b.path = id, path
	return io.NopCloser(strings.NewReader("")), nil, nil
}
func (b *backendStub) WriteFile(_ context.Context, id, path string, _ io.Reader, _ int64, user string) (bool, error) {
	b.calls++
	b.id, b.path, b.user = id, path, user
	return true, nil
}
func validDescriptor() core.BridgeTarget {
	return core.BridgeTarget{RunID: "run", TaskID: "task", SandboxID: "occurrence", Backend: "docker", RuntimeID: "immutable-id", Workdir: "/app", ExecUser: "1000:1000"}
}

type accountBackend struct{ backendStub }

func (b *accountBackend) ExecStream(_ context.Context, id string, c core.Command, _ io.Reader, out, _ io.Writer) (core.CommandResult, error) {
	b.id, b.command = id, c
	uid, _, _ := strings.Cut(c.User, ":")
	if c.Path != "/usr/bin/getent" || !reflect.DeepEqual(c.Args, []string{"passwd", uid}) {
		return core.CommandResult{}, errors.New("unexpected account lookup")
	}
	_, err := io.WriteString(out, "guest:x:"+uid+":"+uid+"::/guest/"+uid+":/bin/sh\n")
	return core.CommandResult{}, err
}

// guestStub implements the guest seam and counts the placements.
type guestStub struct {
	backendStub
	err    error
	staged int
}

func (b *guestStub) PrepareGuest(context.Context, string) (string, error) {
	b.staged++
	return "", b.err
}
func (*guestStub) RemoveGuest(context.Context, string, string) error { return nil }

// The gate follows the guest seam, not the name of the backend. The grant
// keeps a failed placement and asks the backend once.
func TestSupportsGuestFollowsTheSeam(t *testing.T) {
	d := validDescriptor()
	d.Backend = "kubernetes"
	staging := &guestStub{err: errors.New("sandbox refused the helper")}
	b, err := New(t.Context(), d, staging)
	if err != nil {
		t.Fatal(err)
	}
	if !b.SupportsGuest() {
		t.Fatal("a backend with the guest seam is refused")
	}
	for range 2 {
		if path, err := b.PrepareGuest(t.Context()); path != "" || !errors.Is(err, staging.err) {
			t.Fatalf("PrepareGuest = %q, %v", path, err)
		}
	}
	if staging.staged != 1 {
		t.Fatalf("placements = %d, want one attempt for the grant", staging.staged)
	}
	plain := &backendStub{}
	b, err = New(t.Context(), validDescriptor(), plain)
	if err != nil {
		t.Fatal(err)
	}
	if b.SupportsGuest() {
		t.Fatal("a backend without the guest seam passes the gate")
	}
	if path, err := b.PrepareGuest(t.Context()); path != "" || !errors.Is(err, errors.ErrUnsupported) || plain.calls != 0 {
		t.Fatalf("PrepareGuest = %q, %v, backend calls %d", path, err, plain.calls)
	}
}

func TestGuestIdentityResolvesConfiguredHome(t *testing.T) {
	t.Setenv("HOME", "/host")
	for _, uid := range []string{"26001", "26002"} {
		d := validDescriptor()
		d.ExecUser = uid + ":" + uid
		backend := &accountBackend{}
		b, err := New(t.Context(), d, backend)
		if err != nil {
			t.Fatal(err)
		}
		user := b.GuestIdentity(t.Context())
		if backend.id != d.RuntimeID || backend.command.Dir != d.Workdir || backend.command.User != d.ExecUser || user.UID != uid || user.Name != "guest" {
			t.Fatal(user, backend.command)
		}
		for _, name := range []string{"identity-marker", "~/identity-marker"} {
			if got, ok := user.ResolvePath(name); !ok || got != "/guest/"+uid+"/identity-marker" {
				t.Fatal(got, ok)
			}
		}
		if got, ok := user.ResolvePath("/absolute"); !ok || got != "/absolute" {
			t.Fatal(got, ok)
		}
		if _, ok := user.ResolvePath("~other/path"); ok {
			t.Fatal("resolved another user's home")
		}
	}
}
func TestBorrowedCommandRejectsUnsupportedAndRevokedTargets(t *testing.T) {
	backend := &backendStub{}
	b, err := New(t.Context(), validDescriptor(), backend)
	if err != nil {
		t.Fatal(err)
	}
	if b.SupportsPTY() {
		t.Fatal("unsupported PTY advertised")
	}
	b.Revoke()
	if _, err := b.ExecStream(t.Context(), core.Command{Path: "/bin/true"}, nil, nil, nil); err == nil {
		t.Fatal("revoked command succeeded")
	}
	if backend.calls != 0 {
		t.Fatal("unsupported or revoked command reached the backend")
	}
}
func TestBorrowedPreservesDefaultsAndRejectsInvalidCommands(t *testing.T) {
	backend := &backendStub{}
	b, err := New(context.Background(), validDescriptor(), backend)
	if err != nil {
		t.Fatal(err)
	}
	result, err := b.ExecStream(context.Background(), core.Command{Path: "/bin/true", Args: []string{"a b", ""}}, nil, io.Discard, io.Discard)
	if err != nil || result.ExitCode != 7 || backend.id != "immutable-id" || backend.command.Dir != "/app" || backend.command.User != "1000:1000" || len(backend.command.Args) != 2 {
		t.Fatalf("lost defaults or argv: %+v %+v %v", result, backend.command, err)
	}
	_, err = b.ExecStream(context.Background(), core.Command{Path: "relative"}, nil, io.Discard, io.Discard)
	if err == nil || backend.calls != 1 {
		t.Fatalf("invalid command reached backend: %v", err)
	}
	_, err = b.ExecStream(context.Background(), core.Command{Path: "/bin/true", Dir: "/", User: "0:0"}, nil, io.Discard, io.Discard)
	if err != nil || backend.command.Dir != "/" || backend.command.User != "0:0" {
		t.Fatalf("lost overrides: %+v %v", backend.command, err)
	}
}
func TestBorrowedRejectsMismatchedIdentityAndOwnership(t *testing.T) {
	for _, backendName := range []string{"docker", "remote-exec"} {
		d := validDescriptor()
		d.Backend = backendName
		d.TaskID = "../other"
		backend := &backendStub{}
		if _, err := New(context.Background(), d, backend); err == nil || len(backend.validated) != 0 {
			t.Fatalf("cross-task descriptor reached %s backend: %v", backendName, err)
		}
	}
	d := validDescriptor()
	if _, err := New(context.Background(), d, &backendStub{validationErr: errors.New("wrong immutable runtime")}); err == nil {
		t.Fatal("failed backend validation accepted")
	}
}

func TestBorrowedDelegatesBackendSupportAndResourceIdentity(t *testing.T) {
	for _, validationErr := range []error{nil, errors.New("resource belongs to a different task")} {
		name := "accepted"
		if validationErr != nil {
			name = "rejected"
		}
		t.Run(name, func(t *testing.T) {
			d := validDescriptor()
			d.Backend = "remote-exec"
			backend := &backendStub{validationErr: validationErr}
			borrowed, err := New(context.Background(), d, backend)
			if len(backend.validated) != 1 || !reflect.DeepEqual(backend.validated[0], d) {
				t.Fatalf("provider did not receive the immutable grant: %+v", backend.validated)
			}
			if validationErr != nil {
				if !errors.Is(err, validationErr) || borrowed != nil {
					t.Fatalf("failed provider validation admitted target: borrowed=%v err=%v", borrowed, err)
				}
				return
			}
			if err != nil || borrowed == nil {
				t.Fatalf("valid alternative backend denied: %v", err)
			}
		})
	}
}

func TestBorrowedRejectsMalformedBackendBeforeProviderAdmission(t *testing.T) {
	for _, name := range []string{"", "../remote", "remote exec", "remote\nexec", strings.Repeat("x", 129)} {
		t.Run(name, func(t *testing.T) {
			d := validDescriptor()
			d.Backend = name
			backend := &backendStub{}
			if _, err := New(context.Background(), d, backend); err == nil || len(backend.validated) != 0 {
				t.Fatalf("invalid backend reached provider: validations=%d err=%v", len(backend.validated), err)
			}
		})
	}
}

func TestBorrowedRevocationClosesAdmissionWithoutBackendOperations(t *testing.T) {
	backend := &backendStub{}
	borrowed, err := New(context.Background(), validDescriptor(), backend)
	if err != nil {
		t.Fatal(err)
	}
	// Closing bridge access does not depend on sandbox availability or mutate it.
	backend.validationErr = errors.New("backend unavailable")
	borrowed.Revoke()
	if _, err := borrowed.ExecStream(context.Background(), core.Command{Path: "/bin/true"}, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("command admitted after revocation")
	}
	if _, err := borrowed.StatFile(context.Background(), "/app/f"); err == nil {
		t.Fatal("stat admitted after revocation")
	}
	if _, _, err := borrowed.OpenFile(context.Background(), "/app/f"); err == nil {
		t.Fatal("read admitted after revocation")
	}
	if _, err := borrowed.WriteFile(context.Background(), "/app/f", strings.NewReader("x"), 1); err == nil {
		t.Fatal("write admitted after revocation")
	}
	borrowed.Revoke()
	if backend.calls != 0 || len(backend.validated) != 1 {
		t.Fatalf("revocation reached sandbox backend: executions=%d validations=%d", backend.calls, len(backend.validated))
	}
}

// New files and parents belong to the exec user, so a write carries the
// descriptor's user together with its immutable runtime.
func TestBorrowedWriteFilePassesRuntimeAndExecUser(t *testing.T) {
	backend := &backendStub{}
	borrowed, err := New(context.Background(), validDescriptor(), backend)
	if err != nil {
		t.Fatal(err)
	}
	created, err := borrowed.WriteFile(context.Background(), "/app/f", strings.NewReader("x"), 1)
	if err != nil || !created || backend.id != "immutable-id" || backend.path != "/app/f" || backend.user != "1000:1000" {
		t.Fatalf("write reached %q %q as %q: %v %v", backend.id, backend.path, backend.user, created, err)
	}
}
