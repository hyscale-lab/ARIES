package kubernetes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/deployment"
)

// wrongArgumentExit is how aries-guest answers a wrong argument count.
const wrongArgumentExit = 1

// cantCreate is the exit of the upload script when it cannot create the file,
// sysexits' EX_CANTCREAT. Nothing of the script stays then.
const cantCreate = 73

// failedUpload is an upload exit that is not cantCreate: the script failed
// after it created the file, or kubectl gave its own status.
const failedUpload = 1

// kubectlFailure is the exit of kubectl when kubectl itself fails. It has the
// same number as wrongArgumentExit.
const kubectlFailure = 1

// guestTestBinary stands in for the bytes of the helper.
const guestTestBinary = "\x7fELF\x00guest\xff"

// pipeOverflow is more than a pipe buffer holds.
const pipeOverflow = 4 << 20

// marker ends the output of the self-check after the file exited. The ticket
// names this text.
const marker = "aries-guest"

// rand.Text gives 26 characters of the RFC 4648 base32 alphabet.
var guestPathPattern = regexp.MustCompile(`^/\.aries-guest-[A-Z2-7]{26}$`)

const (
	// stagingBound is the bound that the bridge gives the whole placement:
	// defaultBridgeCleanup in pkg/bridge/grpc.
	stagingBound = 20 * time.Second
	// hungBound is short. A fake that hangs ends at this bound, so that a
	// test does not wait.
	hungBound = 50 * time.Millisecond
	// processBound is the bound of a candidate in a test with real processes.
	// It must also cover the real upload and the real self-check of the next
	// candidate, which take longer than the calls of a fake.
	processBound = time.Second
)

// The Manager satisfies the guest seam of a bridge target.
var _ interface {
	PrepareGuest(context.Context, string) (string, error)
	RemoveGuest(context.Context, string, string) error
} = (*Manager)(nil)

// podArgs is the kubectl argv of one exec in the test pod. input selects -i.
func podArgs(input bool, command ...string) []string {
	args := []string{"exec", "-n", "aries", testPod, "-c", containerName}
	if input {
		args = append(args, "-i")
	}
	return append(append(args, "--"), command...)
}

// guestPod answers the kubectl calls of the guest tests from a model of the
// pod. home is the output of the $HOME lookup, uploadExit gives the exit of
// the upload of one target, selfExit gives the exit of the self-check, and
// fail makes one call a transport failure.
type guestPod struct {
	home    string
	present map[string]bool
	// readOnly marks a directory whose check refuses the image user.
	readOnly   func(directory string) bool
	uploadExit func(target string) int
	selfExit   func(target string) int
	fail       func(kind, target string) error
}

// refusedRoot answers an upload with cantCreate in the container root only.
func refusedRoot(target string) int {
	if path.Dir(target) == "/" {
		return cantCreate
	}
	return 0
}

// refusedEverywhere answers each upload with cantCreate.
func refusedEverywhere(string) int { return cantCreate }

// guestCall names one remote argv of a guest call: home, upload, check, rm or
// stat. target is its last argument.
func guestCall(args []string) (kind, target string) {
	remote := args[slices.Index(args, "--")+1:]
	target = remote[len(remote)-1]
	script := ""
	if len(remote) > 2 {
		script = remote[2]
	}
	switch script {
	case podHomeScript:
		return "home", target
	case guestWritableScript:
		return "writable", target
	case statScript:
		return "stat", target
	case guestProbeScript:
		return "check", target
	}
	switch remote[0] {
	case "/bin/sh":
		return "upload", target
	case "rm":
		return "rm", target
	}
	return "check", target
}

func (pod *guestPod) respond(ctx context.Context, args []string, _ []byte, stdout, stderr io.Writer) error {
	// kubectl does not start a call on a cancelled context.
	if err := ctx.Err(); err != nil {
		return err
	}
	kind, target := guestCall(args)
	if pod.fail != nil {
		if err := pod.fail(kind, target); err != nil {
			return err
		}
	}
	switch kind {
	case "home":
		_, _ = io.WriteString(stdout, pod.home)
	case "writable":
		if pod.readOnly != nil && pod.readOnly(target) {
			return exitError(refusedExit)
		}
	case "upload":
		if pod.uploadExit != nil && pod.uploadExit(target) != 0 {
			return exitError(pod.uploadExit(target))
		}
		pod.present[target] = true
	case "rm":
		delete(pod.present, target)
	case "stat":
		if !pod.present[target] {
			_, _ = fmt.Fprintf(stderr, "stat: cannot statx '%s': No such file or directory\n", target)
			return exitError(missingExit)
		}
		_, _ = io.WriteString(stdout, "0 81a4\n")
	default:
		// The wrapper of the self-check ran: it prints the marker after the
		// file exited.
		_, _ = io.WriteString(stdout, marker)
		code := wrongArgumentExit
		if pod.selfExit != nil {
			code = pod.selfExit(target)
		}
		return exitError(code)
	}
	return nil
}

func newGuestManager(t *testing.T, pod *guestPod) (*Manager, *fakeKubectl) {
	t.Helper()
	manager, fake := newTestManager(t, Options{})
	pod.present = map[string]bool{}
	fake.respond = pod.respond
	return manager, fake
}

// uploads lists the target of each call that carries stdin.
func uploads(fake *fakeKubectl) []string {
	var targets []string
	for _, call := range fake.calls {
		if slices.Contains(call, "-i") {
			targets = append(targets, call[len(call)-1])
		}
	}
	return targets
}

// carried lists the stdin of each upload, in the order of uploads.
func carried(fake *fakeKubectl) [][]byte {
	var inputs [][]byte
	for index, call := range fake.calls {
		if slices.Contains(call, "-i") {
			inputs = append(inputs, fake.inputs[index])
		}
	}
	return inputs
}

func assertCalls(t *testing.T, fake *fakeKubectl, want [][]string) {
	t.Helper()
	if !slices.EqualFunc(fake.calls, want, slices.Equal[[]string, string]) {
		t.Fatalf("kubectl calls = %q, want %q", fake.calls, want)
	}
}

func TestStageGuestUploadsTheBinaryThenRunsTheFile(t *testing.T) {
	manager, fake := newGuestManager(t, &guestPod{})
	placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
	// RemoveGuest must accept the path later.
	if err != nil || !guestPathPattern.MatchString(placed) || !guestFile(placed) {
		t.Fatalf("StageGuest = %q, %v", placed, err)
	}
	want := [][]string{
		podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
		podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", placed),
		podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", placed),
	}
	assertCalls(t, fake, want)
	if inputs := carried(fake); len(inputs) != 1 || !bytes.Equal(inputs[0], []byte(guestTestBinary)) || len(fake.inputs) != len(want) {
		t.Fatalf("kubectl inputs = %q", fake.inputs)
	}
	// Each staging gets its own random name.
	again, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
	if err != nil || again == placed {
		t.Fatalf("second StageGuest = %q, %v; the first gave %q", again, err, placed)
	}
}

// The check of a directory comes before its upload. A directory that the
// image user cannot write to gets no upload, so the upload that kubectl may
// not end is never sent there.
func TestStageGuestChecksTheDirectoryBeforeTheUpload(t *testing.T) {
	readOnlyRoot := func(directory string) bool { return directory == "/" }
	t.Run("next directory", func(t *testing.T) {
		// The non-root image of the live run: $HOME is the container root,
		// so /tmp is the next candidate that gets an upload.
		manager, fake := newGuestManager(t, &guestPod{home: "/", readOnly: readOnlyRoot, uploadExit: refusedRoot})
		placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
		if err != nil || path.Dir(placed) != "/tmp" {
			t.Fatalf("StageGuest = %q, %v", placed, err)
		}
		assertCalls(t, fake, [][]string{
			podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
			podArgs(false, "/bin/sh", "-c", podHomeScript),
			podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/tmp"),
			podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", placed),
			podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", placed),
		})
	})
	t.Run("no directory", func(t *testing.T) {
		manager, fake := newGuestManager(t, &guestPod{home: "/home/agent", readOnly: func(string) bool { return true }, uploadExit: refusedEverywhere})
		placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
		// Each check refused: the sandbox alone answered.
		if tried := uploads(fake); placed != "" || err == nil || len(tried) != 0 || !errors.Is(err, deployment.ErrGuestPlacement) {
			t.Fatalf("StageGuest = %q, %v; uploads = %q", placed, err, tried)
		}
		for _, directory := range []string{"/", "/home/agent", "/tmp"} {
			if !strings.Contains(err.Error(), directory+": directory check") {
				t.Errorf("error %q does not name the check of %s", err, directory)
			}
		}
	})
	t.Run("failed check", func(t *testing.T) {
		// A transport failure of the check ends the attempt, as a failed
		// $HOME lookup does.
		failure := errors.New("connection reset")
		pod := &guestPod{}
		pod.fail = func(kind, _ string) error {
			if kind == "writable" {
				return failure
			}
			return nil
		}
		manager, fake := newGuestManager(t, pod)
		placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
		// A transport failure of the check is not an answer of the sandbox.
		if tried := uploads(fake); placed != "" || !errors.Is(err, failure) || len(tried) != 0 || errors.Is(err, deployment.ErrGuestPlacement) {
			t.Fatalf("StageGuest = %q, %v; uploads = %q", placed, err, tried)
		}
		assertCalls(t, fake, [][]string{podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/")})
	})
}

// A read-only root, then a $HOME mounted noexec, push the file to /tmp. The
// rejected file is removed before the next directory is tried.
func TestStageGuestTriesRootHomeThenTmp(t *testing.T) {
	const noExec = 126
	manager, fake := newGuestManager(t, &guestPod{
		home:       "/home/agent",
		uploadExit: refusedRoot,
		selfExit: func(target string) int {
			if strings.HasPrefix(target, "/home/") {
				return noExec
			}
			return wrongArgumentExit
		},
	})
	placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
	if err != nil || path.Dir(placed) != "/tmp" || !guestFile(placed) {
		t.Fatalf("StageGuest = %q, %v", placed, err)
	}
	name := path.Base(placed)
	home := "/home/agent/" + name
	want := [][]string{
		podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
		podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", "/"+name),
		podArgs(false, "/bin/sh", "-c", podHomeScript),
		podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/home/agent"),
		podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", home),
		podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", home),
		podArgs(false, "rm", "-f", "--", home),
		podArgs(false, "/bin/sh", "-c", statScript, "aries-stat", home),
		podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/tmp"),
		podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", placed),
		podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", placed),
	}
	assertCalls(t, fake, want)
	inputs := carried(fake)
	if len(inputs) != len(guestDirectories) {
		t.Fatalf("uploads = %d, want one per directory", len(inputs))
	}
	for _, input := range inputs {
		if string(input) != guestTestBinary {
			t.Fatalf("upload input = %q", input)
		}
	}
}

// An upload exit other than cantCreate can leave a file: the script failed
// after it created the file, or kubectl gave its own status. The file is
// removed before the next directory is tried.
func TestStageGuestRemovesTheFileAfterAFailedUpload(t *testing.T) {
	manager, fake := newGuestManager(t, &guestPod{home: "/home/agent", uploadExit: func(target string) int {
		if path.Dir(target) == "/" {
			return failedUpload
		}
		return 0
	}})
	placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
	if err != nil || !strings.HasPrefix(placed, "/home/agent/") || !guestFile(placed) {
		t.Fatalf("StageGuest = %q, %v", placed, err)
	}
	name := path.Base(placed)
	want := [][]string{
		podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
		podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", "/"+name),
		podArgs(false, "rm", "-f", "--", "/"+name),
		podArgs(false, "/bin/sh", "-c", statScript, "aries-stat", "/"+name),
		podArgs(false, "/bin/sh", "-c", podHomeScript),
		podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/home/agent"),
		podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", placed),
		podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", placed),
	}
	assertCalls(t, fake, want)
}

// kubectl also exits 1 when kubectl itself fails before it runs the file.
// Then the wrapper never ran and stdout has no marker. Exit 1 alone does not
// prove a run: the candidate is rejected, removed, and the next one is tried.
func TestStageGuestRejectsAKubectlExitWithoutTheMarker(t *testing.T) {
	pod := &guestPod{home: "/home/agent"}
	// Only the self-check in the container root answers as a failed kubectl.
	pod.fail = func(kind, target string) error {
		if kind == "check" && path.Dir(target) == "/" {
			return exitError(kubectlFailure)
		}
		return nil
	}
	manager, fake := newGuestManager(t, pod)
	placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
	if err != nil || path.Dir(placed) != "/home/agent" || !guestFile(placed) {
		t.Fatalf("StageGuest = %q, %v", placed, err)
	}
	name := path.Base(placed)
	want := [][]string{
		podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
		podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", "/"+name),
		podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", "/"+name),
		podArgs(false, "rm", "-f", "--", "/"+name),
		podArgs(false, "/bin/sh", "-c", statScript, "aries-stat", "/"+name),
		podArgs(false, "/bin/sh", "-c", podHomeScript),
		podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/home/agent"),
		podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", placed),
		podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", placed),
	}
	assertCalls(t, fake, want)
}

// Revocation cancels the context of the caller while the upload runs. The
// discard of the candidate must still run, on a context that is alive and
// bounded. On the context of the caller, the rejected file stays.
func TestStageGuestDiscardsOnAFreshBoundedContext(t *testing.T) {
	const cleanupBound = time.Second
	pod := &guestPod{}
	manager, fake := newGuestManager(t, pod)
	manager.options.CleanupTimeout = cleanupBound
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pod.fail = func(kind, _ string) error {
		if kind == "upload" {
			cancel()
			return context.Canceled
		}
		return nil
	}
	// The context of a call is cancelled after the call, so look at it when
	// the discard runs.
	var alive, bounded bool
	var deadline time.Time
	model := pod.respond
	fake.respond = func(ctx context.Context, args []string, stdin []byte, stdout, stderr io.Writer) error {
		if kind, _ := guestCall(args); kind == "rm" {
			alive = ctx.Err() == nil
			deadline, bounded = ctx.Deadline()
		}
		return model(ctx, args, stdin, stdout, stderr)
	}
	placed, err := manager.StageGuest(ctx, testPod, []byte(guestTestBinary))
	tried := uploads(fake)
	if placed != "" || !errors.Is(err, context.Canceled) || len(tried) != 1 {
		t.Fatalf("StageGuest = %q, %v; uploads = %q", placed, err, tried)
	}
	if !alive {
		t.Fatal("the discard did not run on a live context")
	}
	if !bounded || time.Until(deadline) > cleanupBound {
		t.Fatal("the discard has no bound")
	}
	if pod.present[tried[0]] {
		t.Fatal("the rejected file is still in the pod")
	}
	assertCalls(t, fake, [][]string{
		podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
		podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", tried[0]),
		podArgs(false, "rm", "-f", "--", tried[0]),
		podArgs(false, "/bin/sh", "-c", statScript, "aries-stat", tried[0]),
	})
}

// The helper can be larger than the stdin cap of Exec. The upload must go
// through the stream, which has no cap.
func TestStageGuestUploadsABinaryAboveTheExecStdinCap(t *testing.T) {
	// One MiB above the cap of Exec.
	oversized := bytes.Repeat([]byte("g"), maxExecInput+1<<20)
	manager, fake := newGuestManager(t, &guestPod{})
	if placed, err := manager.StageGuest(context.Background(), testPod, oversized); err != nil || !guestFile(placed) {
		t.Fatalf("StageGuest = %q, %v", placed, err)
	}
	if inputs := carried(fake); len(inputs) != 1 || !bytes.Equal(inputs[0], oversized) {
		t.Fatalf("uploads = %d, want one upload of %d bytes", len(inputs), len(oversized))
	}
}

// A transport failure of the self-check or of the $HOME lookup ends the
// attempt. The bridge keeps the error, so the backend must not upload again.
// A failed upload is different: its discard is confirmed, then the next
// directory is tried.
func TestStageGuestStopsAfterATransportFailure(t *testing.T) {
	failure := errors.New("connection reset")
	for name, failing := range map[string]func(kind, target string) bool{
		"root self-check": func(kind, target string) bool { return kind == "check" && path.Dir(target) == "/" },
		"home lookup":     func(kind, _ string) bool { return kind == "home" },
	} {
		t.Run(name, func(t *testing.T) {
			// Only the home lookup needs a refused root upload first.
			pod := &guestPod{home: "/home/agent", uploadExit: func(target string) int {
				if name == "home lookup" {
					return refusedRoot(target)
				}
				return 0
			}}
			pod.fail = func(kind, target string) error {
				if failing(kind, target) {
					return failure
				}
				return nil
			}
			manager, fake := newGuestManager(t, pod)
			placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
			// A transport failure is not an answer of the sandbox.
			if placed != "" || !errors.Is(err, failure) || errors.Is(err, deployment.ErrGuestPlacement) {
				t.Fatalf("StageGuest = %q, %v", placed, err)
			}
			tried := uploads(fake)
			if len(tried) != 1 {
				t.Fatalf("uploads after the failure = %q", tried)
			}
			root := tried[0]
			want := map[string][][]string{
				"root self-check": {
					podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
					podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", root),
					podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", root),
					podArgs(false, "rm", "-f", "--", root),
					podArgs(false, "/bin/sh", "-c", statScript, "aries-stat", root),
				},
				"home lookup": {
					podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
					podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", root),
					podArgs(false, "/bin/sh", "-c", podHomeScript),
				},
			}[name]
			assertCalls(t, fake, want)
		})
	}
}

// A hung or failed upload must not use the bound of the caller: each
// candidate has a shorter bound of its own, and its check, its upload and its
// self-check share that one bound. When the discard of the candidate is
// confirmed and the caller is still alive, the next directory is tried. The
// failed path gets no second upload.
func TestStageGuestTriesTheNextDirectoryAfterAFailedUpload(t *testing.T) {
	original := guestCandidateTimeout
	guestCandidateTimeout = hungBound
	t.Cleanup(func() { guestCandidateTimeout = original })
	failure := errors.New("connection reset")
	for name, fail := range map[string]func(context.Context) error{
		// The upload returns only when its context ends, as kubectl did not
		// return in the live run.
		"hangs": func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
		"transport failure": func(context.Context) error { return failure },
	} {
		t.Run(name, func(t *testing.T) {
			pod := &guestPod{home: "/home/agent"}
			manager, fake := newGuestManager(t, pod)
			model := pod.respond
			// bound and started describe the context of the upload in the
			// container root.
			var bound, started time.Time
			// homeBounds holds the deadline of each call of the candidate in
			// $HOME, by kind. homeStarted is the time of the first of them.
			homeBounds := map[string]time.Time{}
			var homeStarted time.Time
			fake.respond = func(ctx context.Context, args []string, stdin []byte, stdout, stderr io.Writer) error {
				kind, target := guestCall(args)
				switch {
				case kind == "upload" && path.Dir(target) == "/":
					// kubectl can fail after the pod received bytes.
					pod.present[target] = true
					started = time.Now()
					bound, _ = ctx.Deadline()
					return fail(ctx)
				case target == "/home/agent" || path.Dir(target) == "/home/agent":
					// The check names the directory. The upload and the
					// self-check name the file in it.
					if len(homeBounds) == 0 {
						homeStarted = time.Now()
					}
					homeBounds[kind], _ = ctx.Deadline()
				}
				return model(ctx, args, stdin, stdout, stderr)
			}
			ctx, cancel := context.WithTimeout(t.Context(), stagingBound)
			defer cancel()
			placed, err := manager.StageGuest(ctx, testPod, []byte(guestTestBinary))
			if err != nil || path.Dir(placed) != "/home/agent" {
				t.Fatalf("StageGuest = %q, %v; the next directory was not tried", placed, err)
			}
			if bound.IsZero() {
				t.Fatal("the upload in / had no bound")
			}
			if bound.Sub(started) > guestCandidateTimeout {
				t.Fatalf("the upload had the bound %v, want at most %v", bound.Sub(started), guestCandidateTimeout)
			}
			if ctx.Err() != nil {
				t.Fatalf("the upload used the bound of the caller: %v", ctx.Err())
			}
			// The check, the upload and the self-check of one candidate share
			// one bound, and that bound is the bound of a candidate.
			first, seen := homeBounds["writable"]
			bounds := map[string]time.Duration{}
			for kind, deadline := range homeBounds {
				bounds[kind] = deadline.Sub(homeStarted)
			}
			if !seen || first.Sub(homeStarted) > guestCandidateTimeout || homeBounds["upload"] != first || homeBounds["check"] != first {
				t.Fatalf("the calls of the candidate in $HOME have the bounds %v, want one bound of at most %v", bounds, guestCandidateTimeout)
			}
			root := "/" + path.Base(placed)
			if pod.present[root] {
				t.Fatal("the file of the failed candidate is still in the pod")
			}
			assertCalls(t, fake, [][]string{
				podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
				podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", root),
				podArgs(false, "rm", "-f", "--", root),
				podArgs(false, "/bin/sh", "-c", statScript, "aries-stat", root),
				podArgs(false, "/bin/sh", "-c", podHomeScript),
				podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/home/agent"),
				podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", placed),
				podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", placed),
			})
		})
	}
}

// Every directory refuses the file. The error names each directory, no
// directory receives a second upload, and the error is the refusal of the
// sandbox.
func TestStageGuestNamesEachRefusedDirectory(t *testing.T) {
	manager, fake := newGuestManager(t, &guestPod{home: "/home/agent", uploadExit: refusedEverywhere})
	placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
	tried := uploads(fake)
	if placed != "" || err == nil || len(tried) != len(guestDirectories) || !errors.Is(err, deployment.ErrGuestPlacement) {
		t.Fatalf("StageGuest = %q, %v; uploads = %q", placed, err, tried)
	}
	name := path.Base(tried[0])
	want := []string{"/" + name, "/home/agent/" + name, "/tmp/" + name}
	if !slices.Equal(tried, want) {
		t.Fatalf("uploads = %q, want %q", tried, want)
	}
	for _, target := range want {
		if !strings.Contains(err.Error(), target) {
			t.Errorf("error %q does not name %s", err, target)
		}
	}
	for _, call := range fake.calls {
		if kind, _ := guestCall(call); kind != "home" && kind != "writable" && kind != "upload" {
			t.Fatalf("kubectl calls = %q: a file was run or removed", fake.calls)
		}
	}
}

// $HOME is a candidate only when it is absolute and is not another candidate.
func TestStageGuestUsesAnAbsoluteDistinctHome(t *testing.T) {
	for home, directories := range map[string][]string{
		"":             {"/", "/tmp"},
		"relative":     {"/", "/tmp"},
		"/":            {"/", "/tmp"},
		"/tmp":         {"/", "/tmp"},
		"/tmp/":        {"/", "/tmp"},
		"/home/agent/": {"/", "/home/agent", "/tmp"},
		"//home/agent": {"/", "/home/agent", "/tmp"},
	} {
		t.Run(home, func(t *testing.T) {
			manager, fake := newGuestManager(t, &guestPod{home: home, uploadExit: refusedEverywhere})
			if placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary)); err == nil || placed != "" {
				t.Fatalf("StageGuest = %q, %v; every directory refuses", placed, err)
			}
			tried := uploads(fake)
			if len(tried) != len(directories) {
				t.Fatalf("uploads = %q, want %d directories %q", tried, len(directories), directories)
			}
			for index, target := range tried {
				if path.Dir(target) != directories[index] {
					t.Errorf("upload %d = %q, want directory %s", index, target, directories[index])
				}
			}
		})
	}
}

// A refusal of the sandbox is an answer of the sandbox alone: each directory
// refused the file, or the file did not run there. Exit 1 is not an answer:
// kubectl gives it on its own failure, and the upload script ends with it.
// The check of a directory follows the same rule. A transport failure ends
// the answers, also when each later directory refuses the file.
func TestStageGuestNamesOnlyAnAnswerOfTheSandbox(t *testing.T) {
	const (
		notExecutable = 126
		notStarted    = 127
		// A path that stops at its first upload sends one or none.
		oneUpload = 1
		noUpload  = 0
	)
	for name, test := range map[string]struct {
		pod     *guestPod
		refused bool
		// uploads is the number of calls that carry the binary.
		uploads int
	}{
		"the file does not run": {&guestPod{home: "/home/agent", selfExit: func(string) int { return notExecutable }}, true, len(guestDirectories)},
		"each directory refuses in its own way": {&guestPod{home: "/home/agent", uploadExit: func(target string) int {
			switch path.Dir(target) {
			case "/":
				return cantCreate
			case "/tmp":
				return notStarted
			}
			return 0
		}, selfExit: func(target string) int {
			if path.Dir(target) == "/home/agent" {
				return notExecutable
			}
			return wrongArgumentExit
		}}, true, len(guestDirectories)},
		"the upload exits 1 in each directory": {&guestPod{home: "/home/agent", uploadExit: func(string) int { return failedUpload }}, false, len(guestDirectories)},
		"kubectl fails before each self-check": {&guestPod{home: "/home/agent", fail: func(kind, _ string) error {
			if kind == "check" {
				return exitError(kubectlFailure)
			}
			return nil
		}}, false, len(guestDirectories)},
		"kubectl fails before each directory check": {&guestPod{home: "/home/agent", fail: func(kind, _ string) error {
			if kind == "writable" {
				return exitError(kubectlFailure)
			}
			return nil
		}}, false, noUpload},
		"an upload does not start and its discard is not confirmed": {&guestPod{home: "/home/agent", uploadExit: func(string) int { return notStarted }, fail: func(kind, _ string) error {
			if kind == "stat" {
				return errors.New("connection reset")
			}
			return nil
		}}, false, oneUpload},
		"a transport failure of an upload, then each directory refuses": {&guestPod{home: "/home/agent", uploadExit: refusedEverywhere, fail: func(kind, target string) error {
			if kind == "upload" && path.Dir(target) == "/" {
				return errors.New("connection reset")
			}
			return nil
		}}, false, len(guestDirectories)},
	} {
		t.Run(name, func(t *testing.T) {
			manager, fake := newGuestManager(t, test.pod)
			placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
			tried := uploads(fake)
			if placed != "" || err == nil || len(tried) != test.uploads {
				t.Fatalf("StageGuest = %q, %v; uploads = %q", placed, err, tried)
			}
			if errors.Is(err, deployment.ErrGuestPlacement) != test.refused {
				t.Fatalf("refusal of the sandbox = %v, want %v: %v", errors.Is(err, deployment.ErrGuestPlacement), test.refused, err)
			}
		})
	}
}

// The guide of the gRPC bridge states the number of the kubectl calls of the
// longest placement. This test counts them for the two longest paths.
func TestStageGuestCountsItsCalls(t *testing.T) {
	const noExec = 126
	for name, test := range map[string]struct {
		uploadExit func(string) int
		calls      int
	}{
		"the root takes the file and each self-check refuses": {func(string) int { return 0 }, 16},
		"the root refuses the file with exit 73":              {refusedRoot, 13},
	} {
		t.Run(name, func(t *testing.T) {
			pod := &guestPod{home: "/home/agent", uploadExit: test.uploadExit, selfExit: func(string) int { return noExec }}
			manager, fake := newGuestManager(t, pod)
			placed, err := manager.StageGuest(context.Background(), testPod, []byte(guestTestBinary))
			if placed != "" || err == nil || len(fake.calls) != test.calls || len(uploads(fake)) != len(guestDirectories) {
				t.Fatalf("StageGuest = %q, %v; %d calls, want %d; uploads = %q", placed, err, len(fake.calls), test.calls, uploads(fake))
			}
		})
	}
}

// RemoveGuest runs rm on the one staging file and confirms its absence. A
// failed or refused absence check is an error, not an absence.
func TestRemoveGuestRunsRmThenConfirmsAbsence(t *testing.T) {
	const (
		file          = "/home/agent/" + guestPrefix + "ABC"
		failedRemoval = 1
	)
	failure := errors.New("connection reset")
	for name, test := range map[string]struct {
		present bool
		rmFails bool
		rmLies  bool
		// statErr is the answer of the absence check when it does not answer.
		statErr error
		// refused makes fs.ErrPermission the expected error class.
		refused bool
		wantErr bool
		calls   int
	}{
		"removed":        {present: true, calls: 2},
		"already absent": {calls: 2},
		"still present":  {present: true, rmLies: true, wantErr: true, calls: 2},
		"rm fails":       {present: true, rmFails: true, wantErr: true, calls: 1},
		"stat fails":     {present: true, statErr: failure, wantErr: true, calls: 2},
		"stat refused":   {present: true, statErr: exitError(refusedExit), refused: true, wantErr: true, calls: 2},
	} {
		t.Run(name, func(t *testing.T) {
			pod := &guestPod{}
			manager, fake := newGuestManager(t, pod)
			pod.present[file] = test.present
			model := pod.respond
			if test.rmFails || test.statErr != nil {
				pod.fail = func(kind, _ string) error {
					switch {
					case kind == "rm" && test.rmFails:
						return exitError(failedRemoval)
					case kind == "stat":
						return test.statErr
					}
					return nil
				}
			}
			if test.rmLies {
				// rm exits 0, but the file stays.
				fake.respond = func(ctx context.Context, args []string, stdin []byte, stdout, stderr io.Writer) error {
					if kind, _ := guestCall(args); kind == "rm" {
						return nil
					}
					return model(ctx, args, stdin, stdout, stderr)
				}
			}
			err := manager.RemoveGuest(context.Background(), testPod, file)
			if (err != nil) != test.wantErr || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) != test.refused {
				t.Fatalf("RemoveGuest = %v, wantErr %v, refused %v", err, test.wantErr, test.refused)
			}
			if test.statErr != nil && !errors.Is(err, test.statErr) && !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("RemoveGuest = %v: the cause of the absence check is hidden", err)
			}
			want := [][]string{
				podArgs(false, "rm", "-f", "--", file),
				podArgs(false, "/bin/sh", "-c", statScript, "aries-stat", file),
			}[:test.calls]
			assertCalls(t, fake, want)
		})
	}
}

// A discard that cannot be confirmed ends the attempt, also when the upload
// hung. The file can still be in the sandbox, so no other directory is tried.
func TestStageGuestStopsWhenADiscardIsNotConfirmed(t *testing.T) {
	const noExec = 126
	for cause, hungUpload := range map[string]bool{"self-check refuses": false, "upload hangs": true} {
		for name, statErr := range map[string]error{
			"stat fails":   errors.New("connection reset"),
			"stat refused": exitError(refusedExit),
		} {
			t.Run(cause+", "+name, func(t *testing.T) {
				pod := &guestPod{home: "/home/agent"}
				pod.fail = func(kind, _ string) error {
					if kind == "stat" {
						return statErr
					}
					return nil
				}
				manager, fake := newGuestManager(t, pod)
				if hungUpload {
					// The bound of the candidate ends the upload.
					original := guestCandidateTimeout
					guestCandidateTimeout = hungBound
					t.Cleanup(func() { guestCandidateTimeout = original })
					model := pod.respond
					fake.respond = func(ctx context.Context, args []string, stdin []byte, stdout, stderr io.Writer) error {
						if kind, _ := guestCall(args); kind == "upload" {
							<-ctx.Done()
							return ctx.Err()
						}
						return model(ctx, args, stdin, stdout, stderr)
					}
				} else {
					// The self-check refuses the file, so its discard runs.
					pod.selfExit = func(string) int { return noExec }
				}
				ctx, cancel := context.WithTimeout(t.Context(), stagingBound)
				defer cancel()
				placed, err := manager.StageGuest(ctx, testPod, []byte(guestTestBinary))
				tried := uploads(fake)
				// A file that can stay in the sandbox is not a clean refusal.
				if placed != "" || err == nil || len(tried) != 1 || errors.Is(err, deployment.ErrGuestPlacement) {
					t.Fatalf("StageGuest = %q, %v; uploads = %q", placed, err, tried)
				}
				if hungUpload && !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("StageGuest = %v: the bound of the candidate did not end the upload", err)
				}
				want := [][]string{
					podArgs(false, "/bin/sh", "-c", guestWritableScript, "sh", "/"),
					podArgs(true, "/bin/sh", "-c", guestUploadScript, "sh", tried[0]),
				}
				if !hungUpload {
					want = append(want, podArgs(false, "/bin/sh", "-c", guestProbeScript, "sh", tried[0]))
				}
				want = append(want,
					podArgs(false, "rm", "-f", "--", tried[0]),
					podArgs(false, "/bin/sh", "-c", statScript, "aries-stat", tried[0]))
				assertCalls(t, fake, want)
			})
		}
	}
}

// Only a file that StageGuest can return is a valid name.
func TestRemoveGuestRejectsAnInvalidNameBeforeAnyExec(t *testing.T) {
	for _, name := range []string{
		"", "relative/" + guestPrefix + "x", "/tmp/other", "/" + guestPrefix,
		"/tmp/" + guestPrefix + "x/", "/tmp/" + guestPrefix + "x/child", "/tmp/a/../" + guestPrefix + "x",
		"/tmp/\x00" + guestPrefix + "x",
	} {
		manager, fake := newGuestManager(t, &guestPod{})
		if err := manager.RemoveGuest(context.Background(), testPod, name); err == nil {
			t.Errorf("RemoveGuest(%q) accepted", name)
		}
		if len(fake.calls) != 0 {
			t.Errorf("RemoveGuest(%q) ran %q", name, fake.calls)
		}
	}
}

// The helper is read from beside the running bridge, where the bridge image
// ships it. A missing helper refuses before any exec.
func TestPrepareGuestReadsTheGuestBesideTheBridge(t *testing.T) {
	const executable = 0o755
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	guest := filepath.Join(filepath.Dir(self), guestExecutable)
	t.Cleanup(func() { _ = os.Remove(guest) })
	if err := os.WriteFile(guest, []byte(guestTestBinary), executable); err != nil {
		t.Fatal(err)
	}
	manager, fake := newGuestManager(t, &guestPod{})
	placed, err := manager.PrepareGuest(context.Background(), testPod)
	inputs := carried(fake)
	if err != nil || !guestPathPattern.MatchString(placed) || len(inputs) != 1 || string(inputs[0]) != guestTestBinary {
		t.Fatalf("PrepareGuest = %q, %v, inputs %q", placed, err, inputs)
	}
	if err := os.Remove(guest); err != nil {
		t.Fatal(err)
	}
	fake.calls, fake.inputs = nil, nil
	if placed, err := manager.PrepareGuest(context.Background(), testPod); err == nil || placed != "" || len(fake.calls) != 0 {
		t.Fatalf("missing helper: PrepareGuest = %q, %v, calls %q", placed, err, fake.calls)
	}
}

// StageGuest runs through the real kubectl transport: a stand-in for kubectl
// runs each remote argv on the host, so the file meets a real filesystem and
// the self-check runs a real executable. The candidates point at one
// temporary directory.
func TestStageGuestRunsThroughTheLocalKubectl(t *testing.T) {
	const (
		staged   = 0o555
		writable = 0o755
	)
	root := t.TempDir()
	original := guestDirectories
	guestDirectories = []string{root}
	t.Cleanup(func() { guestDirectories = original })
	kubectl := filepath.Join(t.TempDir(), "kubectl")
	standIn := "#!/bin/sh\nwhile [ \"$1\" != -- ]; do shift; done\nshift\nexec \"$@\"\n"
	if err := os.WriteFile(kubectl, []byte(standIn), writable); err != nil {
		t.Fatal(err)
	}
	manager, err := New(Options{KubectlPath: kubectl})
	if err != nil {
		t.Fatal(err)
	}
	// The helper is a real executable that exits 1, large enough to cross
	// the pipe in many pieces.
	helper := append([]byte("#!/bin/sh\nexit 1\n#"), bytes.Repeat([]byte("x"), pipeOverflow)...)
	placed, err := manager.StageGuest(context.Background(), testPod, helper)
	info, statErr := os.Stat(placed)
	if err != nil || path.Dir(placed) != root || !guestPathPattern.MatchString("/"+path.Base(placed)) || statErr != nil || info.Mode().Perm() != staged {
		t.Fatalf("StageGuest = %q, %v; file %v, %v", placed, err, info, statErr)
	}
	if got, err := os.ReadFile(placed); err != nil || !bytes.Equal(got, helper) {
		t.Fatalf("content = %d bytes, %v; want %d", len(got), err, len(helper))
	}
	if err := manager.RemoveGuest(context.Background(), testPod, placed); err != nil {
		t.Fatalf("RemoveGuest = %v", err)
	}
	if _, err := os.Stat(placed); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("file after RemoveGuest = %v", err)
	}
}

const (
	// hangDirectory names the directory below which the stand-in hangs an
	// upload, after the check of the directory ran for real.
	hangDirectory = "ARIES_TEST_KUBECTL_HANG"
	// callsLog receives one line for each call of the stand-in.
	callsLog = "ARIES_TEST_KUBECTL_CALLS"
)

// hungKubectl is a stand-in for kubectl. It does what kubectl did in the live
// run of K4: when the pod refuses an upload, or when the upload hangs, it
// holds its stdin open and does not return, until the context ends it.
//   - The image user cannot write to the container root, and its $HOME is the
//     root. The check of / gives 77. An upload to the root hangs. No file is
//     ever in the root: rm -f succeeds, and the absence check sees no file.
//   - An upload below the directory in hangDirectory hangs. The check of
//     that directory runs for real.
//
// Each other call runs its remote command on the host. Each call writes one
// line to the file in callsLog: the input marker, a tab, and the last
// argument.
const hungKubectl = `#!/bin/sh
input=
for argument; do [ "$argument" = -i ] && input=yes; done
while [ "$1" != -- ]; do shift; done
shift
for target; do :; done
printf '%s\t%s\n' "$input" "$target" >>"$ARIES_TEST_KUBECTL_CALLS"
case "$target" in
/) exit 77;;
/.aries-guest-*)
	if [ -n "$input" ]; then
		echo "sh: 3: cannot create $target: Permission denied" >&2
		exec sleep infinity
	fi
	[ "$1" = rm ] && exit 0
	echo "stat: cannot statx '$target': No such file or directory" >&2
	exit 66;;
esac
if [ -n "$input" ] && [ -n "$ARIES_TEST_KUBECTL_HANG" ]; then
	case "$target" in
	"$ARIES_TEST_KUBECTL_HANG"/*) exec sleep infinity;;
	esac
fi
export HOME=/
exec "$@"
`

// newHungKubectl returns a Manager that runs hungKubectl, and the file where
// the stand-in records its calls.
func newHungKubectl(t *testing.T) (*Manager, string) {
	t.Helper()
	const writable = 0o755
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv(callsLog, calls)
	kubectl := filepath.Join(t.TempDir(), "kubectl")
	if err := os.WriteFile(kubectl, []byte(hungKubectl), writable); err != nil {
		t.Fatal(err)
	}
	manager, err := New(Options{KubectlPath: kubectl})
	if err != nil {
		t.Fatal(err)
	}
	return manager, calls
}

// kubectlCalls reads the lines that the stand-in wrote, one for each call.
func kubectlCalls(t *testing.T, calls string) []string {
	t.Helper()
	content, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
}

// sentUploads lists the target of each call that carried stdin.
func sentUploads(calls []string) []string {
	var sent []string
	for _, call := range calls {
		if input, target, _ := strings.Cut(call, "\t"); input != "" {
			sent = append(sent, target)
		}
	}
	return sent
}

// pointGuestCandidates makes the candidates the given directories, for one
// test.
func pointGuestCandidates(t *testing.T, directories ...string) {
	t.Helper()
	original := guestDirectories
	guestDirectories = directories
	t.Cleanup(func() { guestDirectories = original })
}

// The defect of the live run of K4: the image user cannot write to the
// container root. The pod refuses the upload there at once, but kubectl keeps
// its stdin open and does not return. Without the check of the directory, that
// upload uses the whole bound of the caller and no other directory is tried.
// With it, the upload is never sent, and the next directory takes the file.
func TestStageGuestPlacesTheHelperWhenTheRootUploadWouldHang(t *testing.T) {
	const (
		helper = "#!/bin/sh\nexit 1\n"
		staged = 0o555
	)
	// The last candidate stands for /tmp, so that the test writes no file
	// into /tmp of the host.
	sandboxTmp := t.TempDir()
	pointGuestCandidates(t, "/", homeDirectory, sandboxTmp)
	manager, calls := newHungKubectl(t)
	ctx, cancel := context.WithTimeout(t.Context(), stagingBound)
	defer cancel()
	placed, err := manager.StageGuest(ctx, testPod, []byte(helper))
	if err != nil || path.Dir(placed) != sandboxTmp {
		t.Fatalf("StageGuest = %q, %v", placed, err)
	}
	lines := kubectlCalls(t, calls)
	// The check of / is the first call, and no upload goes to /.
	if sent := sentUploads(lines); lines[0] != "\t/" || !slices.Equal(sent, []string{placed}) {
		t.Fatalf("the check of / must come first and %s must get the only upload; kubectl calls:\n%s", placed, strings.Join(lines, "\n"))
	}
	info, err := os.Stat(placed)
	if err != nil || info.Mode().Perm() != staged {
		t.Fatalf("file = %v, %v", info, err)
	}
	if got, err := os.ReadFile(placed); err != nil || string(got) != helper {
		t.Fatalf("content = %q, %v", got, err)
	}
	if err := manager.RemoveGuest(context.Background(), testPod, placed); err != nil {
		t.Fatalf("RemoveGuest = %v", err)
	}
	if _, err := os.Stat(placed); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("file after RemoveGuest = %v", err)
	}
}

// The bound of one candidate stops an upload that kubectl does not end, also
// when the check of the directory passed. The discard is confirmed, and the
// next directory takes the file. The helper is larger than a pipe, so kubectl
// still has stdin to send when the bound ends it.
func TestStageGuestBoundsAHungUploadThroughTheRealKubectl(t *testing.T) {
	helper := append([]byte("#!/bin/sh\nexit 1\n#"), bytes.Repeat([]byte("x"), pipeOverflow)...)
	hung, next := t.TempDir(), t.TempDir()
	pointGuestCandidates(t, hung, next)
	original := guestCandidateTimeout
	guestCandidateTimeout = processBound
	t.Cleanup(func() { guestCandidateTimeout = original })
	manager, calls := newHungKubectl(t)
	t.Setenv(hangDirectory, hung)
	ctx, cancel := context.WithTimeout(t.Context(), stagingBound)
	defer cancel()
	placed, err := manager.StageGuest(ctx, testPod, helper)
	if err != nil || path.Dir(placed) != next {
		t.Fatalf("StageGuest = %q, %v; the next directory was not tried", placed, err)
	}
	if sent := sentUploads(kubectlCalls(t, calls)); len(sent) != 2 || path.Dir(sent[0]) != hung || sent[1] != placed {
		t.Fatalf("uploads sent = %q", sent)
	}
	if entries, err := os.ReadDir(hung); err != nil || len(entries) != 0 {
		t.Fatalf("the directory of the hung upload holds %v, %v", entries, err)
	}
	if got, err := os.ReadFile(placed); err != nil || !bytes.Equal(got, helper) {
		t.Fatalf("content = %d bytes, %v; want %d", len(got), err, len(helper))
	}
}

// The real upload script meets a real filesystem and the host sh.
func TestGuestUploadScriptCreatesTheFileAndRefusesToOverwrite(t *testing.T) {
	const mode = 0o555
	content := []byte("#!/bin/sh\nexit 1\n\x00\x7fELF\xff")
	target := filepath.Join(t.TempDir(), guestPrefix+"host")
	run := func() error {
		command := exec.Command("/bin/sh", "-c", guestUploadScript, "sh", target)
		command.Stdin = bytes.NewReader(content)
		return command.Run()
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != mode {
		t.Fatalf("mode = %v, %v, want %o", info, err, mode)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("content = %q, %v", got, err)
	}
	// An existing entry is refused with cantCreate and stays unchanged.
	var exit *exec.ExitError
	if err := run(); !errors.As(err, &exit) || exit.ExitCode() != cantCreate {
		t.Fatalf("overwrite = %v, want exit %d", err, cantCreate)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("content after the refusal = %q, %v", got, err)
	}
}

// The wrapper of the self-check prints the marker after the file exited, also
// when the file did not run. So the exit code tells what the file did, and a
// missing marker tells that the wrapper did not run.
func TestGuestProbeScriptPrintsTheMarkerAfterTheFile(t *testing.T) {
	const (
		executable        = 0o755
		notExecutableMode = 0o644
		notExecutable     = 126
		absentExit        = 127
	)
	target := filepath.Join(t.TempDir(), "helper")
	for name, test := range map[string]struct {
		// A mode of 0 leaves the file absent.
		mode fs.FileMode
		exit int
	}{
		"helper exits 1": {executable, wrongArgumentExit},
		"not executable": {notExecutableMode, notExecutable},
		"absent":         {0, absentExit},
	} {
		t.Run(name, func(t *testing.T) {
			_ = os.Remove(target)
			if test.mode != 0 {
				if err := os.WriteFile(target, []byte("#!/bin/sh\nexit 1\n"), test.mode); err != nil {
					t.Fatal(err)
				}
			}
			var stdout bytes.Buffer
			command := exec.Command("/bin/sh", "-c", guestProbeScript, "sh", target)
			command.Stdout = &stdout
			err := command.Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != test.exit || stdout.String() != marker {
				t.Fatalf("exit %v, stdout %q; want exit %d and %q", err, stdout.String(), test.exit, marker)
			}
		})
	}
}

// A directory that refuses the file gives the same exit and holds nothing of
// the script afterwards. Root bypasses the mode bits.
func TestGuestUploadScriptLeavesNothingInADirectoryThatRefusesIt(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	const writable = 0o755
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, writable) })
	command := exec.Command("/bin/sh", "-c", guestUploadScript, "sh", filepath.Join(locked, guestPrefix+"locked"))
	var exit *exec.ExitError
	if err := command.Run(); !errors.As(err, &exit) || exit.ExitCode() != cantCreate {
		t.Fatalf("read-only directory = %v, want exit %d", err, cantCreate)
	}
	if entries, err := os.ReadDir(locked); err != nil || len(entries) != 0 {
		t.Fatalf("entries = %v, %v", entries, err)
	}
}

// The real check meets a real directory and the host sh. A directory that
// takes a file from this user gives 0. A directory without write permission
// or without search permission gives refusedExit. The check creates nothing.
// Root bypasses directory permissions.
func TestGuestWritableScriptRefusesADirectoryThatTakesNoFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	const (
		takesFile = 0o755
		readOnly  = 0o555
		noSearch  = 0o600
		accepted  = 0
	)
	for name, test := range map[string]struct {
		mode fs.FileMode
		exit int
	}{
		"writable":       {takesFile, accepted},
		"read-only":      {readOnly, refusedExit},
		"not searchable": {noSearch, refusedExit},
	} {
		t.Run(name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "candidate")
			if err := os.Mkdir(directory, test.mode); err != nil {
				t.Fatal(err)
			}
			err := exec.Command("/bin/sh", "-c", guestWritableScript, "sh", directory).Run()
			code := accepted
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if code != test.exit {
				t.Fatalf("check = exit %d, want %d", code, test.exit)
			}
			if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
				t.Fatalf("the check left entries = %v, %v", entries, err)
			}
		})
	}
}

// The bridge gives the whole placement stagingBound. Each candidate can take
// guestCandidateTimeout, so all the candidates together must stay inside it.
func TestGuestCandidatesEndInsideTheStagingBoundOfTheBridge(t *testing.T) {
	if bound := time.Duration(len(guestDirectories)) * guestCandidateTimeout; bound >= stagingBound {
		t.Fatalf("%d candidates can take %v; the bridge allows %v", len(guestDirectories), bound, stagingBound)
	}
}
