package driver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	k "github.com/hyscale-lab/aries/pkg/deployment/kubernetes"
)

const (
	// unconfirmed is the cleanup error of a grant that lost a helper attachment.
	unconfirmed = "guest release not confirmed"
	// helperBound is the time that the bridge gives to the placement of the helper:
	// defaultBridgeCleanup in pkg/bridge/grpc/bridge.go.
	helperBound = 20 * time.Second
	private     = 0700
	// guestPattern is a helper file in one of the directories that the backend
	// tries: the container root, /root, /tmp and a directory under /home.
	guestPattern = `^(/|/root/|/tmp/|/home/[a-z0-9_-]+/)\.aries-guest-[A-Z0-9]{26}$`
	// guestMode is the first argument of the helper for a process.
	guestMode = "process"
	// Exit codes of the remote commands: absent is the answer of the absence check,
	// cantCreate is the answer of the upload when a directory refuses the file,
	// notWritable is the answer of the directory check for such a directory,
	// helperUsage is the answer of the self-check that runs the helper without an
	// argument, and 126 and 127 are the answers of the shell for a file that it
	// cannot start.
	absent, cantCreate, notWritable, helperUsage, notExecutableExit, notFoundExit = 66, 73, 77, 1, 126, 127
	// placementRefusal is the text of deployment.ErrGuestPlacement.
	placementRefusal = "deployment cannot place the guest helper"
	// setprivExit is the exit of setpriv of util-linux 2.38 and 2.39 that cannot
	// change the user. A local container of the task image gave it.
	setprivExit = notFoundExit
	// helperName is the helper beside the driver, as the bridge image ships it.
	helperName = "bin/aries-guest"
	// helperFileMode is the mode that the placement gives to the helper file.
	helperFileMode = "555"
	// procMounts is the mount table of a container.
	procMounts = "/proc/mounts"
	// fixtureMounts is the first part of the entrypoint of the fixture pod:
	// four mounts of a tmpfs, three without execution and one with it. The pod
	// then runs fixtureSleep, so that it stays Ready for its row.
	fixtureMounts = "mount -t tmpfs -o noexec,mode=1777 tmpfs /tmp; mount -t tmpfs -o noexec,mode=0755 tmpfs /mnt/noexec; mount -t tmpfs -o noexec,mode=1777 tmpfs /home/guest; mount -t tmpfs -o mode=0755 tmpfs /mnt/exec"
	fixtureSleep  = "sleep infinity"
)

// noexecPoints are the directories of the fixture pod where a tmpfs is mounted
// without execution. execPoint must permit execution.
var (
	noexecPoints = []string{"/tmp", "/mnt/noexec", "/home/guest"}
	execPoint    = "/mnt/exec"
)

// mountCount is a command that counts the lines of a mount table that are one
// of the directories and have the flag noexec in their options. The count of
// every mount without execution includes what runc mounts (/proc, /sys,
// /dev/shm and more). A match on the whole line also counts the volume under
// /mnt/noexec, because its mount point has that name: the test is on the
// fourth field.
func mountCount(file string, points ...string) string {
	terms := make([]string, len(points))
	for i, point := range points {
		terms[i] = fmt.Sprintf("$2==%q", point)
	}
	return fmt.Sprintf(`awk '(%s)&&$4~/noexec/{n++} END{print n+0}' %s`, strings.Join(terms, "||"), file)
}

// refusedCandidate is the answer of one directory that takes the file but
// cannot run it: the directory check, the upload, the self-check, then the
// removal and the check of the absence. refusedCalls are the exit codes of
// the kubectl calls of a placement where the container root fails the
// directory check, and the home directory and /tmp take the file but cannot
// run it: the check, the lookup of $HOME, then refusedCandidate two times.
// stagingCalls are those of a placement in the container root: the directory
// check, the upload and the self-check. removalCalls are those of its
// removal: rm and the check of the absence. The bound of the bridge is for
// stagingCalls.
var (
	refusedCandidate = []int{0, 0, notExecutableExit, 0, absent}
	refusedCalls     = slices.Concat([]int{notWritable, 0}, refusedCandidate, refusedCandidate)
	stagingCalls     = []int{0, 0, helperUsage}
	removalCalls     = []int{0, absent}
)

// noexecPod is a fixture pod with CAP_SYS_ADMIN and without an AppArmor
// profile. Its entrypoint mounts a tmpfs on four directories: three without
// execution and one with it. The root is read-only. So the directory check
// refuses the container root, and the home directory and /tmp take the file
// but cannot run it. readOnlyRootFilesystem is a field of the securityContext
// of the container: at the level of the container, the API server drops it
// and gives no error.
const noexecPod = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"%s","namespace":"` + ns + `","labels":{"aries.run":"%s","aries.component":"fixture"}},
"spec":{"restartPolicy":"Never","automountServiceAccountToken":false,"enableServiceLinks":false,"terminationGracePeriodSeconds":5,
"containers":[{"name":"runtime","image":"%s","command":["/bin/sh","-c","%s"],"env":[{"name":"HOME","value":"/home/guest"}],
"securityContext":{"capabilities":{"add":["SYS_ADMIN"]},"appArmorProfile":{"type":"Unconfined"},"readOnlyRootFilesystem":true},
"volumeMounts":[{"name":"tmp","mountPath":"/tmp"},{"name":"exec","mountPath":"/mnt/exec"},{"name":"noexec","mountPath":"/mnt/noexec"},{"name":"home","mountPath":"/home/guest"}]}],
"volumes":[{"name":"tmp","emptyDir":{}},{"name":"exec","emptyDir":{}},{"name":"noexec","emptyDir":{}},{"name":"home","emptyDir":{}}]}}`

// noexecManifest is the manifest of the fixture pod of a run, as kubectl
// reads it from stdin. The entrypoint has no character that JSON escapes, so
// it goes in the template as it is.
func noexecManifest(run, image string) string {
	return fmt.Sprintf(noexecPod, run+"-noexec", run, image, fixtureMounts+"; exec "+fixtureSleep)
}

// timedKubectl wraps kubectl. It records the start, the end, the exit code and
// the arguments of each call, so the fixture times each call of a placement.
// An argument can have many lines, as the upload script has. Newlines become
// spaces, so that each record is one line.
const timedKubectl = `#!/bin/sh
start=$(date +%s%N)
kubectl "$@"
code=$?
printf '%s %s %s %s\n' "$start" "$(date +%s%N)" "$code" "$(printf '%s' "$*" | tr '\n' ' ')" >>'LOG'
exit $code`

// standInKubectl stands in for kubectl when the backend places the helper
// without a cluster. POD names the pod whose answers it gives. Each answer
// is one that the live run of K4 saw or that the pod's mounts cause: the
// exit of the directory check, of the upload, of the self-check, of the
// removal and of the check of the absence. For the pod of the fixture, the
// node gave the answers of / and of $HOME in its diagnostic R3-B.
const standInKubectl = `#!/bin/sh
case "$POD" in
noexec) refused=/ readonly=/ home=/home/guest; noexec="/home/guest /tmp" ;;
nonroot) refused=/ readonly=/ home=/ ;;
sandbox) home=/root ;;
*) echo "stand-in kubectl: unknown pod $POD" >&2; exit 99 ;;
esac
while [ "$1" != -- ]; do shift; done
shift
# $1 is the remote command. For a script, $3 is the script and $5 is its argument.
dir=${5%/*}; dir=${dir:-/}
case "$1" in
rm) exit 0 ;;
/bin/sh) case "$3" in
	'[ -w '*) [ "$5" = "$refused" ] && exit 77; exit 0 ;;
	'printf %s "$HOME"') printf %s "$home"; exit 0 ;;
	*'cat >>"$1"'*) cat >/dev/null; [ "$dir" = "$readonly" ] && exit 73; exit 0 ;;
	'"$1"; '*) printf aries-guest; case " $noexec " in *" $dir "*) exit 126 ;; esac; exit 1 ;;
	*'stat -L -c'*) exit 66 ;;
	esac ;;
esac
echo "stand-in kubectl: unknown call: $*" >&2
exit 99`

// writeTimedKubectl writes the wrapper of kubectl into dir. It returns the
// wrapper and the file of its records. The file exists before the wrapper
// runs: placementChecks reads it before the first call, and the wrapper only
// appends.
func writeTimedKubectl(t *testing.T, dir string) (string, string) {
	t.Helper()
	log := filepath.Join(dir, "kubectl-timed.log")
	must(t, os.WriteFile(log, nil, private))
	must(t, os.WriteFile(filepath.Join(dir, "kubectl-timed"), []byte(strings.ReplaceAll(timedKubectl, "LOG", log)), private))
	return filepath.Join(dir, "kubectl-timed"), log
}

// seeded phases start with the fixture files in the guest root.
func seeded(phase string) bool {
	return phase == "api" || phase == "guest" || phase == "placement" || phase == "place" || phase == "setpriv"
}

// guestPlacement is the seam of a backend that places the helper. The
// assertion keeps this file compiling against a candidate without the seam.
type guestPlacement interface {
	StageGuest(context.Context, string, []byte) (string, error)
	PrepareGuest(context.Context, string) (string, error)
	RemoveGuest(context.Context, string, string) error
}

// timedCall is one kubectl call that kubectl-timed recorded.
type timedCall struct {
	start, end int64
	code       int
	args       string
}

// timedCalls reads the recorded calls of the wrapper.
func timedCalls(t *testing.T, file string) []timedCall {
	t.Helper()
	data, err := os.ReadFile(file)
	must(t, err)
	var calls []timedCall
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		field := strings.SplitN(line, " ", 4)
		if len(field) != 4 {
			t.Fatal("kubectl-timed record", line)
		}
		var c timedCall
		for i, value := range []*int64{&c.start, &c.end} {
			*value, err = strconv.ParseInt(field[i], 10, 64)
			must(t, err)
		}
		c.code, err = strconv.Atoi(field[2])
		must(t, err)
		c.args = field[3]
		calls = append(calls, c)
	}
	return calls
}

// exitCodes lists the exit code of each recorded call.
func exitCodes(calls []timedCall) []int {
	var codes []int
	for _, c := range calls {
		codes = append(codes, c.code)
	}
	return codes
}

// report logs each recorded call and compares its exit codes. With bounded,
// it also compares the total time of the calls with the bound that the bridge
// gives to the staging. Without it, the total time is on record only.
func report(t *testing.T, name string, calls []timedCall, exits []int, bounded bool) {
	t.Helper()
	total := time.Duration(0)
	for i, c := range calls {
		total += time.Duration(c.end - c.start)
		t.Logf("%s: kubectl call %d of %d: exit %d in %d ms: %.160s", name, i+1, len(calls), c.code, time.Duration(c.end-c.start).Milliseconds(), c.args)
	}
	if codes := exitCodes(calls); fmt.Sprint(codes) != fmt.Sprint(exits) {
		t.Errorf("%s: exit codes %v, want %v", name, codes, exits)
	}
	if !bounded {
		t.Logf("%s: %d kubectl calls in %d ms", name, len(calls), total.Milliseconds())
		return
	}
	t.Logf("%s: %d kubectl calls in %d ms against the bound of %d ms", name, len(calls), total.Milliseconds(), helperBound.Milliseconds())
	if total >= helperBound {
		t.Errorf("%s: the calls took %s, the bound is %s", name, total, helperBound)
	}
}

// output runs kubectl and returns both streams of the remote command.
func output(ctx context.Context, args ...string) (string, string, error) {
	cmd := kubectl(ctx, args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	return strings.TrimSpace(out.String()), strings.TrimSpace(errOut.String()), err
}

// placementChecks runs on the node, with the kubectl of the driver:
//   - the exit code of the kubelet for a helper that cannot start;
//   - the time of each kubectl call when three candidates are refused;
//   - the time of each call of a placement in the sandbox and of its removal.
//
// The fixture pod lives only for the first two parts.
func placementChecks(t *testing.T, ctx context.Context, run, image, id, log string, manager, timed *k.Manager) {
	t.Helper()
	fixtureID := run + "-noexec"
	cmd := kubectl(ctx, "create", "--validate=false", "-f", "-")
	cmd.Stdin = strings.NewReader(noexecManifest(run, image))
	must(t, cmd.Run())
	removed := false
	removeFixture := func(ctx context.Context) error {
		if removed {
			return nil
		}
		if err := manager.Stop(ctx, fixtureID); err != nil {
			return err
		}
		if get(t, ctx, "pod", fixtureID, "--ignore-not-found", "-o", "name") != "" {
			return errors.New("fixture pod remains: " + fixtureID)
		}
		removed = true
		t.Log("fixture pod absent", fixtureID)
		return nil
	}
	// The second safety net: the phase removes the pod itself after its row.
	own(t, removeFixture)
	if err := kubectl(ctx, "wait", "--for=condition=Ready", "pod/"+fixtureID, "--timeout="+cleanup.String()).Run(); err != nil {
		state, _, _ := output(ctx, "get", "pod", fixtureID, "-o", "jsonpath={.status.containerStatuses[*].state}")
		logs, logsErr, _ := output(ctx, "logs", fixtureID)
		t.Fatalf("the fixture pod is not ready: %v; its state: %s; its logs: %q %v", err, state, logs, logsErr)
	}
	for _, row := range []struct {
		name, want string
		count      string
	}{
		{"mounts without execution", strconv.Itoa(len(noexecPoints)), mountCount(procMounts, noexecPoints...)},
		{"mounts without execution on " + execPoint, "0", mountCount(procMounts, execPoint)},
	} {
		out, errOut, err := output(ctx, "exec", fixtureID, "--", "/bin/sh", "-c", row.count)
		t.Logf("%s: %s", row.name, out)
		if err != nil || out != row.want {
			t.Fatalf("%s: %q, want %s: %q %v", row.name, out, row.want, errOut, err)
		}
	}
	binary, err := os.ReadFile(helperName)
	must(t, err)
	put := func(name, mode string) {
		t.Helper()
		var out, errOut bytes.Buffer
		result, err := manager.ExecStream(ctx, fixtureID, core.Command{Path: "/bin/sh", Args: []string{"-ec", `cat >"$1" && chmod "$2" "$1" && stat -c %s "$1"`, "sh", name, mode}}, bytes.NewReader(binary), &out, &errOut)
		if err != nil || result.ExitCode != 0 || strings.TrimSpace(out.String()) != strconv.Itoa(len(binary)) {
			t.Fatalf("helper upload %s: %+v %v %s", name, result, err, errOut.String())
		}
	}
	// The helper is started as the bridge starts it: through the shell that
	// changes directory, then exec.
	for _, row := range []struct {
		name, file, mode string
		exit             int
	}{
		{"an absent file", "/mnt/exec/.aries-guest-absent", "", notFoundExit},
		{"a file that is not executable", "/mnt/exec/.aries-guest-noexec", "644", notExecutableExit},
		{"a noexec mount", "/mnt/noexec/.aries-guest-noexec", "555", notExecutableExit},
		{"the control, an executable file", "/mnt/exec/.aries-guest-control", "555", helperUsage},
	} {
		if row.mode != "" {
			put(row.file, row.mode)
		}
		var out, errOut bytes.Buffer
		result, err := manager.ExecStream(ctx, fixtureID, core.Command{Path: row.file, Args: []string{guestMode}, Dir: "/mnt", StreamProtocol: true}, strings.NewReader(""), &out, &errOut)
		must(t, err)
		t.Logf("kubelet exit for a helper on %s: %d, stdout %q, stderr %q", row.name, result.ExitCode, out.String(), errOut.String())
		if result.ExitCode != row.exit {
			t.Errorf("%s: exit %d, want %d", row.name, result.ExitCode, row.exit)
		}
	}
	guest, ok := any(timed).(guestPlacement)
	if !ok {
		t.Fatal("the backend has no guest placement")
	}
	mark := len(timedCalls(t, log))
	_, err = guest.PrepareGuest(ctx, fixtureID)
	if err == nil || !strings.Contains(err.Error(), placementRefusal) {
		t.Fatal("want a placement refusal", err)
	}
	t.Log("three candidates refused:", err)
	report(t, "placement with three refused candidates", timedCalls(t, log)[mark:], refusedCalls, true)
	// The pod has no role in the rest of the phase. It goes now, and its
	// absence is confirmed now: the safety net above stays for a failure.
	must(t, stop(removeFixture))
	mark = len(timedCalls(t, log))
	path, err := guest.PrepareGuest(ctx, id)
	must(t, err)
	if !regexp.MustCompile(guestPattern).MatchString(path) {
		t.Fatal("helper name", path)
	}
	t.Log("helper placed in the sandbox at", path)
	report(t, "placement in the sandbox", timedCalls(t, log)[mark:], stagingCalls, true)
	mark = len(timedCalls(t, log))
	must(t, guest.RemoveGuest(ctx, id, path))
	// The removal is not a part of the staging. Its time is on record apart.
	report(t, "removal of the helper from the sandbox", timedCalls(t, log)[mark:], removalCalls, false)
}

// helperScript lists the helper files in the directories that the backend
// tries. ROOT is the root of the guest: empty on a node, a directory of the
// host in the offline proof. find exits with 1 for a directory that the user
// cannot read, as /root for an image user other than root, so each directory
// comes after a test that the user can read it.
const helperScript = `find ROOT/ -maxdepth 1 -name '.aries-guest-*' 2>/dev/null; for d in ROOT/root ROOT/tmp ROOT/home; do if [ -r "$d" ]; then find "$d" -maxdepth 2 -name '.aries-guest-*' 2>/dev/null; fi; done`

// helperFiles lists the helper files of a grant in the directories that the
// backend tries. It needs exactly want files with the mode of the placement,
// and returns the list.
func helperFiles(t *testing.T, fixture func(string) string, want int) string {
	t.Helper()
	list := fixture(strings.ReplaceAll(helperScript, "ROOT", ""))
	files := strings.Fields(list)
	if len(files) != want {
		t.Fatalf("helper files %d, want %d: %q", len(files), want, list)
	}
	for _, file := range files {
		if !regexp.MustCompile(guestPattern).MatchString(file) {
			t.Fatal("helper name", file)
		}
		mode, owner := fixture("stat -c %a '"+file+"'"), fixture("stat -c %U:%G '"+file+"'")
		t.Log("helper file", file, "mode", mode, "owner", owner)
		if mode != helperFileMode {
			t.Fatalf("helper file %s has mode %s, want %s", file, mode, helperFileMode)
		}
	}
	return list
}

// cut ends the kubectl processes that carry the helper attachments of a grant.
// The bridge runs them in its pod, on BusyBox.
func cut(t *testing.T, ctx context.Context, bridgeID string) {
	t.Helper()
	// attachment is the end of the argv of kubectl for an attachment of the
	// helper. The character class keeps the pattern from matching its own text
	// in the command line of the shell. count is the form of BusyBox pgrep,
	// which has no option to count.
	const attachment, count = "aries-guest-[A-Z0-9]* process", `pgrep -f "$1" | wc -l`
	before, errOut, err := output(ctx, "exec", bridgeID, "--", "/bin/sh", "-c", count, "count", attachment)
	must(t, err)
	// The reader of the probe has its attachment, so at least one process must exist.
	if _, killErr, err := output(ctx, "exec", bridgeID, "--", "pkill", "-f", attachment); err != nil || killErr != "" {
		t.Fatalf("pkill in the bridge: %v %q %s", err, killErr, errOut)
	}
	after, _, err := output(ctx, "exec", bridgeID, "--", "/bin/sh", "-c", count, "count", attachment)
	must(t, err)
	t.Logf("kubectl processes of the helper attachments in the bridge: %s before the cut, %s after", before, after)
	if before == "0" || after != "0" {
		t.Fatalf("helper attachments in the bridge: %s before the cut, %s after", before, after)
	}
}
