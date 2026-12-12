package openclaw

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	bridgessh "github.com/hyscale-lab/aries/pkg/bridge/ssh"
	"github.com/hyscale-lab/aries/pkg/bridge/ssh/internal/testfixture"
	"github.com/hyscale-lab/aries/pkg/core"
)

// The local fixture substitutes only the fixed alias destination so unit tests
// exercise the real startup script without writing outside their temp directory.
type workspaceExecutor struct {
	recordingExecutor
	workdir, alias, skills string
	calls                  int
	unlinks                int
	refuseUnlink           bool
}

func (s *workspaceExecutor) Workdir() string { return s.workdir }
func (s *workspaceExecutor) ExecStream(ctx context.Context, c core.Command, input io.Reader, stdout, stderr io.Writer) (core.CommandResult, error) {
	if c.Path != remoteShell || c.User != "0:0" || c.Dir != "/" {
		return core.CommandResult{}, errors.New("unexpected command placement")
	}
	var argv []string
	switch {
	case matchesExactArgv(c.Args, "-c", prepareWorkspaceScript, "aries-openclaw-workspace", s.workdir, virtualWorkspace, skillsHomeDirectory):
		s.calls++
		argv = []string{"-c", prepareWorkspaceScript, "aries-openclaw-workspace", s.workdir, s.alias, s.skills}
	case len(c.Args) == 5 && c.Args[0] == "-c" && c.Args[1] == removeSkillsLinkScript && c.Args[2] == "aries-openclaw-skills-unlink":
		s.unlinks++
		if s.refuseUnlink {
			// What a revoked borrowed executor answers.
			return core.CommandResult{ExitCode: -1}, errors.New("bridge target admission closed")
		}
		argv = c.Args
	default:
		return core.CommandResult{}, errors.New("unexpected workspace setup command")
	}
	command := exec.CommandContext(ctx, c.Path, argv...)
	command.Stdin, command.Stdout, command.Stderr = input, stdout, stderr
	err := command.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return core.CommandResult{ExitCode: exit.ExitCode()}, nil
	}
	return core.CommandResult{}, err
}

func TestWorkspaceStartupAndRevocation(t *testing.T) {
	base := t.TempDir()
	workdir := filepath.Join(base, "task with ' quotes")
	if err := os.Mkdir(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	logical := filepath.Join(base, "task-link")
	if err := os.Symlink(workdir, logical); err != nil {
		t.Fatal(err)
	}
	executor := &workspaceExecutor{workdir: logical, alias: filepath.Join(base, "aries", "runtime", "workspace"), skills: filepath.Join(base, "aries", "runtime", "aries-skills-home")}
	dialect := &Dialect{}
	fixture := testfixture.New(t, bridgessh.Options{Dialect: dialect, OutputDir: t.TempDir()})
	server := &Server{manager: fixture.Manager, dialect: dialect}
	if _, err := server.StartTarget(context.Background(), executor); err != nil {
		t.Fatal(err)
	}
	if dialect.validationRoot != workdir {
		t.Fatalf("canonical root = %q", dialect.validationRoot)
	}
	// The copy of the skills belongs to the bridge, outside the task's
	// files, and the link makes the location OpenClaw lists reach it.
	if dialect.skillsHome != executor.skills {
		t.Fatalf("skills copy = %q, want %q", dialect.skillsHome, executor.skills)
	}
	if target, err := os.Readlink(filepath.Join(workdir, ".openclaw")); err != nil || target != executor.skills {
		t.Fatalf(".openclaw link = %q, %v", target, err)
	}
	if info, err := os.Stat(filepath.Join(executor.skills, "sandbox-skills")); err != nil || !info.IsDir() {
		t.Fatalf("copy directory = %v, %v", info, err)
	}
	if entries, err := os.ReadDir(workdir); err != nil || len(entries) != 1 {
		t.Fatalf("task directory gained more than the link: %#v, %v", entries, err)
	}
	validation, refusal := dialect.Prepare(encodeCanonicalTokens([]string{remoteShell, "-c", workdirValidationScript, workdirValidationLabel, virtualWorkspace, virtualWorkspace}), logical)
	if refusal != nil || validation.Command.Dir != logical || validation.Command.Args[3] != workdir || validation.Command.Args[4] != workdir {
		t.Fatalf("physical validation must preserve the sandbox process cwd: %#v, %#v", validation, refusal)
	}
	if _, err := server.StartTarget(context.Background(), executor); err == nil {
		t.Fatal("second start accepted")
	}
	// The managed release cleans the sandbox while borrowed admission is
	// still open and stops the bridge afterwards; the second attempt has
	// nothing left to do.
	if err := server.CleanSandbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := server.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := server.StartTarget(context.Background(), executor); err == nil {
		t.Fatal("start after stop accepted")
	}
	if target, err := os.Readlink(executor.alias); err != nil || target != workdir || executor.calls != 1 {
		t.Fatalf("alias after Stop = %q, %v; setup calls %d", target, err, executor.calls)
	}
	// The bridge's own entry goes before the runner evaluates the
	// candidate, so a benchmark that captures the working directory
	// captures what the task image left. The copy itself is outside those
	// files and goes with the sandbox.
	if _, err := os.Lstat(filepath.Join(workdir, ".openclaw")); !os.IsNotExist(err) || executor.unlinks != 1 {
		t.Fatalf(".openclaw after Stop: %v; unlink calls %d", err, executor.unlinks)
	}
	if info, err := os.Stat(filepath.Join(executor.skills, "sandbox-skills")); err != nil || !info.IsDir() {
		t.Fatalf("copy directory after Stop = %v, %v", info, err)
	}
	if entries, err := os.ReadDir(workdir); err != nil || len(entries) != 0 {
		t.Fatalf("task directory after Stop: %#v, %v", entries, err)
	}
	if err := os.WriteFile(filepath.Join(executor.alias, "after-stop"), []byte("candidate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(workdir, "after-stop")); err != nil || string(data) != "candidate" {
		t.Fatalf("alias no longer reaches candidate: %q %v", data, err)
	}
}

// The entry the bridge removes is its own. A candidate that deleted the link
// and put something of its own at that path keeps it: that work belongs to the
// candidate, and to whatever a benchmark captures from the working directory.
func TestWorkspaceRevocationKeepsACandidatesOwnEntry(t *testing.T) {
	for _, replacement := range []string{"symlink", "file", "directory"} {
		t.Run(replacement, func(t *testing.T) {
			base := t.TempDir()
			workdir := filepath.Join(base, "task")
			if err := os.Mkdir(workdir, 0o755); err != nil {
				t.Fatal(err)
			}
			executor := &workspaceExecutor{workdir: workdir, alias: filepath.Join(base, "aries", "runtime", "workspace"), skills: filepath.Join(base, "aries", "runtime", "aries-skills-home")}
			dialect := &Dialect{}
			fixture := testfixture.New(t, bridgessh.Options{Dialect: dialect, OutputDir: t.TempDir()})
			server := &Server{manager: fixture.Manager, dialect: dialect}
			if _, err := server.StartTarget(context.Background(), executor); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(workdir, ".openclaw")
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			var err error
			switch replacement {
			case "symlink":
				err = os.Symlink(filepath.Join(workdir, "repair"), link)
			case "file":
				err = os.WriteFile(link, []byte("candidate"), 0o600)
			case "directory":
				err = os.Mkdir(link, 0o755)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := server.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(link); err != nil || executor.unlinks != 1 {
				t.Fatalf("candidate entry after Stop: %v; unlink calls %d", err, executor.unlinks)
			}
			if replacement == "symlink" {
				if target, err := os.Readlink(link); err != nil || target != filepath.Join(workdir, "repair") {
					t.Fatalf("candidate link after Stop = %q, %v", target, err)
				}
			}
		})
	}
}

// A removal the sandbox refuses is reported, not swallowed: the managed
// release leaves the control entry unreleased, and the runner's gate keeps a
// working directory that still holds a bridge entry out of evaluation. The
// bridge forgets the entry only once it is gone, so a later attempt still has
// something to remove.
func TestWorkspaceRevocationReportsALinkItCouldNotRemove(t *testing.T) {
	base := t.TempDir()
	workdir := filepath.Join(base, "task")
	if err := os.Mkdir(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	executor := &workspaceExecutor{workdir: workdir, alias: filepath.Join(base, "aries", "runtime", "workspace"), skills: filepath.Join(base, "aries", "runtime", "aries-skills-home"), refuseUnlink: true}
	dialect := &Dialect{}
	fixture := testfixture.New(t, bridgessh.Options{Dialect: dialect, OutputDir: t.TempDir()})
	server := &Server{manager: fixture.Manager, dialect: dialect}
	if _, err := server.StartTarget(context.Background(), executor); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(workdir, ".openclaw")
	err := server.CleanSandbox(context.Background())
	if err == nil || !strings.Contains(err.Error(), link) {
		t.Fatalf("refused removal reported as %v", err)
	}
	if _, readErr := os.Readlink(link); readErr != nil || server.skillsLink != link {
		t.Fatalf("the bridge forgot a link it did not remove: %v, %q", readErr, server.skillsLink)
	}
	if err := server.Stop(context.Background()); err == nil || !strings.Contains(err.Error(), link) {
		t.Fatalf("Stop reported a refused removal as %v", err)
	}
	executor.refuseUnlink = false
	if err := server.CleanSandbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) || executor.unlinks != 3 {
		t.Fatalf(".openclaw after the retry: %v; unlink calls %d", err, executor.unlinks)
	}
}

func TestWorkspaceStartupRefusesCollisionsBeforeListening(t *testing.T) {
	for _, collision := range []string{"file", "directory", "symlink", "dangling-symlink", "ancestor-symlink", "ancestor-file"} {
		t.Run(collision, func(t *testing.T) {
			base := t.TempDir()
			workdir := filepath.Join(base, "task")
			if err := os.Mkdir(workdir, 0o755); err != nil {
				t.Fatal(err)
			}
			parent := filepath.Join(base, "runtime")
			alias := filepath.Join(parent, "workspace")
			var err error
			switch collision {
			case "ancestor-symlink":
				err = os.Symlink(workdir, parent)
			case "ancestor-file":
				err = os.WriteFile(parent, []byte("original"), 0o600)
			default:
				if err = os.Mkdir(parent, 0o755); err != nil {
					t.Fatal(err)
				}
				switch collision {
				case "file":
					err = os.WriteFile(alias, []byte("original"), 0o600)
				case "directory":
					err = os.Mkdir(alias, 0o700)
				case "symlink":
					err = os.Symlink(workdir, alias)
				case "dangling-symlink":
					err = os.Symlink(filepath.Join(base, "missing"), alias)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			watched := alias
			if strings.HasPrefix(collision, "ancestor-") {
				watched = parent
			}
			before, err := os.Lstat(watched)
			if err != nil {
				t.Fatal(err)
			}
			listened := false
			dialect := &Dialect{}
			fixture := testfixture.New(t, bridgessh.Options{Dialect: dialect, OutputDir: t.TempDir(), ResolveListen: func(context.Context) (core.BridgeListen, error) {
				listened = true
				return core.BridgeListen{BindHost: "127.0.0.1"}, nil
			}})
			server := &Server{manager: fixture.Manager, dialect: dialect}
			_, err = server.StartTarget(context.Background(), &workspaceExecutor{workdir: workdir, alias: alias, skills: filepath.Join(base, "skills-home")})
			if err == nil || listened {
				t.Fatalf("collision start = %v; listened %v", err, listened)
			}
			after, err := os.Lstat(watched)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Fatalf("existing entry changed: %v", err)
			}
			if before.Mode().IsRegular() {
				data, err := os.ReadFile(watched)
				if err != nil || string(data) != "original" {
					t.Fatalf("existing content changed: %q %v", data, err)
				}
			}
		})
	}
}

// TestWorkspaceStartupKeepsAnExistingDotOpenClaw pins that a task owning
// .openclaw keeps it: the copy then has no place, and the native skills
// commands stay drained rather than writing into the task's files.
func TestWorkspaceStartupKeepsAnExistingDotOpenClaw(t *testing.T) {
	base := t.TempDir()
	workdir := filepath.Join(base, "task")
	if err := os.MkdirAll(filepath.Join(workdir, ".openclaw"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workdir, ".openclaw", "task-file"), []byte("task-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	dialect := &Dialect{}
	fixture := testfixture.New(t, bridgessh.Options{Dialect: dialect, OutputDir: t.TempDir()})
	server := &Server{manager: fixture.Manager, dialect: dialect}
	executor := &workspaceExecutor{workdir: workdir, alias: filepath.Join(base, "runtime", "workspace"), skills: filepath.Join(base, "runtime", "aries-skills-home")}
	if _, err := server.StartTarget(context.Background(), executor); err != nil {
		t.Fatal(err)
	}
	if dialect.skillsHome != "" {
		t.Fatalf("skills copy = %q, want none", dialect.skillsHome)
	}
	data, err := os.ReadFile(filepath.Join(workdir, ".openclaw", "task-file"))
	if err != nil || string(data) != "task-content" {
		t.Fatalf("task file under .openclaw = %q, %v", data, err)
	}
	upload := encodeCanonicalTokens([]string{remoteShell, "-c", directoryUploadScript, directoryUploadLabel, virtualSkillsWorkspace, virtualRuntimeRoot})
	prepared, refusal := dialect.Prepare(upload, workdir)
	if refusal != nil || prepared.Action != bridgessh.DrainOnly {
		t.Fatalf("native upload without a copy = %#v, %#v", prepared, refusal)
	}
	if err := server.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if executor.unlinks != 0 {
		t.Fatalf("Stop removed an entry it did not create: %d unlink calls", executor.unlinks)
	}
	data, err = os.ReadFile(filepath.Join(workdir, ".openclaw", "task-file"))
	if err != nil || string(data) != "task-content" {
		t.Fatalf("task file under .openclaw after Stop = %q, %v", data, err)
	}
}

// TestWorkspaceStartupRefusesASkillsHomeTheImageOwns covers the other path to
// the copy's own directory: a task image that already holds it, or a symlink
// where it goes. Reusing either would point the bridge's root-run clear at
// files the image placed there, so the copy gets no place and OpenClaw's two
// commands stay drained, as they were before the copy existed.
func TestWorkspaceStartupRefusesASkillsHomeTheImageOwns(t *testing.T) {
	for _, shape := range []string{"directory", "symlink"} {
		t.Run(shape, func(t *testing.T) {
			base := t.TempDir()
			workdir := filepath.Join(base, "task")
			decoy := filepath.Join(base, "task-data")
			skills := filepath.Join(base, "runtime", "aries-skills-home")
			if err := os.MkdirAll(filepath.Join(decoy, "sandbox-skills"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(base, "runtime"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(decoy, "sandbox-skills", "task-file"), []byte("task-content"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(workdir, 0o755); err != nil {
				t.Fatal(err)
			}
			switch shape {
			case "directory":
				if err := os.Rename(decoy, skills); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(decoy, skills); err != nil {
					t.Fatal(err)
				}
			}
			dialect := &Dialect{}
			fixture := testfixture.New(t, bridgessh.Options{Dialect: dialect, OutputDir: t.TempDir()})
			server := &Server{manager: fixture.Manager, dialect: dialect}
			executor := &workspaceExecutor{workdir: workdir, alias: filepath.Join(base, "runtime", "workspace"), skills: skills}
			if _, err := server.StartTarget(context.Background(), executor); err != nil {
				t.Fatal(err)
			}
			if dialect.skillsHome != "" {
				t.Fatalf("skills copy = %q, want none", dialect.skillsHome)
			}
			if entries, err := os.ReadDir(workdir); err != nil || len(entries) != 0 {
				t.Fatalf("task directory gained an entry: %#v, %v", entries, err)
			}
			data, err := os.ReadFile(filepath.Join(skills, "sandbox-skills", "task-file"))
			if err != nil || string(data) != "task-content" {
				t.Fatalf("file under the image's own directory = %q, %v", data, err)
			}
			upload := encodeCanonicalTokens([]string{remoteShell, "-c", directoryUploadScript, directoryUploadLabel, virtualSkillsWorkspace, virtualRuntimeRoot})
			prepared, refusal := dialect.Prepare(upload, workdir)
			if refusal != nil || prepared.Action != bridgessh.DrainOnly {
				t.Fatalf("native upload without a copy = %#v, %#v", prepared, refusal)
			}
			if err := server.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
			if executor.unlinks != 0 {
				t.Fatalf("Stop removed an entry it did not create: %d unlink calls", executor.unlinks)
			}
		})
	}
}

func TestMappedValidationRunsNativeDirectoryChecks(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "sub dir"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		suffix string
		valid  bool
	}{{"", true}, {"/sub dir", true}, {"/missing", false}, {"/link", false}, {"/../escape", false}} {
		plan := prepareRemoteCommand(remoteCommand{argv: []string{remoteShell, "-c", workdirValidationScript, workdirValidationLabel, virtualWorkspace + tc.suffix, virtualWorkspace}}, root, skillsHomeDirectory)
		command := exec.Command(plan.command.Path, plan.command.Args...)
		output, err := command.Output()
		if (err == nil) != tc.valid {
			t.Fatalf("validation %q: %s %v", tc.suffix, output, err)
		}
		if tc.valid && string(bytes.TrimSuffix(output, []byte{'\n'})) != root+tc.suffix {
			t.Fatalf("validated directory = %q", output)
		}
	}
}
