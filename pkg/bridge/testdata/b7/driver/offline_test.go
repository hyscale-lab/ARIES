package driver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/bridge/testdata/b7/check"
	k "github.com/hyscale-lab/aries/pkg/deployment/kubernetes"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestFixturePodManifest decodes the manifest of the fixture pod as kubectl
// does before it creates the pod. On the node of K4, kubectl refused the
// manifest at the offset 442: the entrypoint was in two pairs of quotes.
func TestFixturePodManifest(t *testing.T) {
	const run, image = "b7-4fehlinxftkxdgvsua75qdwlvh", "docker.io/library/aries-debian:b7-1798237082"
	var pod struct {
		Metadata struct{ Name, Namespace string }
		Spec     struct {
			Containers []struct {
				Image   string
				Command []string
			}
		}
	}
	if err := json.Unmarshal([]byte(noexecManifest(run, image)), &pod); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			// kubectl gives the offset of the byte that it refused.
			t.Fatalf("the manifest of the fixture pod is not JSON: json: offset %d: %s", syntax.Offset, syntax)
		}
		t.Fatal(err)
	}
	// The pod has one container.
	if len(pod.Spec.Containers) != 1 {
		t.Fatal("containers", pod.Spec.Containers)
	}
	container := pod.Spec.Containers[0]
	if pod.Metadata.Name != run+"-noexec" || pod.Metadata.Namespace != ns || container.Image != image ||
		!slices.Equal(container.Command, []string{"/bin/sh", "-c", fixtureMounts + "; exec " + fixtureSleep}) {
		t.Fatal("the manifest is not the pod of the placement checks:", pod)
	}
}

// nodeRun is the run tag of the pod that the node ran with the corrected
// manifest, and nodePod is that manifest as the operator wrote it for the
// diagnostic R3-B of k4-live.md (14.7.4).
const (
	nodeRun = "b7-1798279916"
	nodePod = "testdata/diag-ro3-fixed.json"
)

// decode reads a JSON document and keeps each number as it is written.
func decodeJSON(t *testing.T, document string) any {
	t.Helper()
	var root any
	decoder := json.NewDecoder(strings.NewReader(document))
	decoder.UseNumber()
	must(t, decoder.Decode(&root))
	return root
}

// jsonLeaves lists the leaves of a JSON document by path. A path is the keys
// and the indexes from the root, with a dot between them. A leaf is its JSON
// text. A document read through a struct loses a field that the struct does
// not have, as the API server loses a field that is not in its schema.
func jsonLeaves(t *testing.T, root any) map[string]string {
	t.Helper()
	leaves := map[string]string{}
	var walk func(any, string)
	walk = func(node any, at string) {
		children := false
		switch node := node.(type) {
		case map[string]any:
			for key, child := range node {
				walk(child, at+"."+key)
			}
			children = len(node) > 0
		case []any:
			for i, child := range node {
				walk(child, fmt.Sprintf("%s.%d", at, i))
			}
			children = len(node) > 0
		}
		// An empty object and an empty array are leaves.
		if children {
			return
		}
		text, err := json.Marshal(node)
		must(t, err)
		leaves[at[1:]] = string(text)
	}
	walk(root, "")
	return leaves
}

// TestFixturePodReadOnlyRoot reads the manifest of the fixture pod as a
// document, not through a struct. readOnlyRootFilesystem is a field of the
// securityContext of a container. At the level of the container, the API
// server drops it and gives no error: the live run of round 5 got a fixture
// pod with a writable root, and the backend placed the helper in the
// container root (k4-live.md, 14.7.3).
func TestFixturePodReadOnlyRoot(t *testing.T) {
	// field is the field. want is its only path in a Pod.
	const field, want = "readOnlyRootFilesystem", "spec.containers.0.securityContext.readOnlyRootFilesystem"
	leaves := jsonLeaves(t, decodeJSON(t, noexecManifest(nodeRun, "docker.io/library/aries-debian:"+nodeRun)))
	for path := range leaves {
		if strings.HasSuffix(path, "."+field) && path != want {
			t.Fatalf("%s is at %s: the API server drops it there, so the pod has a writable root. Want it at %s", field, path, want)
		}
	}
	if leaves[want] != "true" {
		t.Fatalf("%s is %q, want \"true\"", want, leaves[want])
	}
}

// TestFixturePodNodeObject ties the fixture pod to the pod that the node ran.
// The diagnostic R3-B of k4-live.md (14.7.4) ran the corrected manifest: the
// API object had securityContext.readOnlyRootFilesystem true, the root was
// read-only, the check of / exited 77 and $HOME gave 0, 0, 126, 0, 66. That
// evidence holds for the fixture pod while the two manifests are one
// document. The node returned the keys below for the container of the API
// object and no other (14.7.3).
func TestFixturePodNodeObject(t *testing.T) {
	apiContainerKeys := []string{"command", "env", "image", "imagePullPolicy", "name", "resources", "securityContext", "terminationMessagePath", "terminationMessagePolicy", "volumeMounts"}
	pod := decodeJSON(t, noexecManifest(nodeRun, "docker.io/library/aries-debian:"+nodeRun))
	document, err := os.ReadFile(nodePod)
	must(t, err)
	fixture, node := jsonLeaves(t, pod), jsonLeaves(t, decodeJSON(t, string(document)))
	// The diagnostic gave its pod a name of its own.
	delete(fixture, "metadata.name")
	delete(node, "metadata.name")
	// A leaf that one document lacks prints as (absent).
	name := func(leaves map[string]string, path string) string {
		if value, ok := leaves[path]; ok {
			return value
		}
		return "(absent)"
	}
	var differs []string
	for path := range fixture {
		if fixture[path] != node[path] {
			differs = append(differs, fmt.Sprintf("%s: the fixture has %s, the node has %s", path, name(fixture, path), name(node, path)))
		}
	}
	for path := range node {
		if _, ok := fixture[path]; !ok {
			differs = append(differs, fmt.Sprintf("%s: the fixture has %s, the node has %s", path, name(fixture, path), name(node, path)))
		}
	}
	if len(differs) > 0 {
		slices.Sort(differs)
		t.Errorf("the fixture pod is not the pod of %s: %q", nodePod, differs)
	}
	container := pod.(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	for key := range container {
		if !slices.Contains(apiContainerKeys, key) {
			t.Errorf("the node returned no key %q for the container: the API server drops that key, or the node must show it", key)
		}
	}
}

// TestHelperScript runs the script of helperFiles on a root of this host. A
// directory that the user cannot read stands for /root in a pod with an image
// user other than root. There the live run of K4 gave `command terminated with
// exit code 1`.
func TestHelperScript(t *testing.T) {
	// unreadable is the mode of a directory that the user cannot read: find
	// cannot open it, as it cannot open /root.
	const unreadable = 0o300
	root := t.TempDir()
	placed := []string{root, filepath.Join(root, "tmp"), filepath.Join(root, "home", "user")}
	// other holds a file that is too deep or in a directory that the backend
	// does not try. rootHome stands for /root. It is empty: an image user
	// other than root cannot put a file in it.
	other := []string{filepath.Join(root, "home", "user", "deep"), filepath.Join(root, "etc")}
	rootHome := filepath.Join(root, "root")
	create := func(directory string) string {
		file := filepath.Join(directory, ".aries-guest-"+rand.Text())
		must(t, os.MkdirAll(directory, private))
		must(t, os.WriteFile(file, nil, private))
		return file
	}
	var want []string
	for _, directory := range placed {
		want = append(want, create(directory))
	}
	for _, directory := range other {
		create(directory)
	}
	must(t, os.Mkdir(rootHome, private))
	must(t, os.Chmod(rootHome, unreadable))
	if _, err := os.ReadDir(rootHome); !errors.Is(err, fs.ErrPermission) {
		t.Skipf("this user reads a directory of the mode %#o", unreadable)
	}
	run := func(env []string) (string, string, error) {
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-xec", strings.ReplaceAll(helperScript, "ROOT", root))
		var out, trace bytes.Buffer
		cmd.Stdout, cmd.Stderr, cmd.Env = &out, &trace, env
		err := cmd.Run()
		return out.String(), trace.String(), err
	}
	// find lists the files in the order of its directories.
	slices.Sort(want)
	out, trace, err := run(os.Environ())
	if err != nil {
		t.Fatalf("the script of the helper list: %v: %s", err, trace)
	}
	files := strings.Fields(out)
	slices.Sort(files)
	if !slices.Equal(files, want) {
		t.Fatalf("helper files %s, want %s", files, want)
	}
	// A failure of find itself still fails the script.
	if _, _, err := run([]string{"PATH=" + t.TempDir()}); err == nil {
		t.Fatal("the script did not fail without find")
	}
}

// TestGuestPattern gives guestPattern the paths that the backend makes: the
// name of rand.Text below each directory that it tries. The live run of K4
// placed the helper in the container root, and the pattern refused it.
func TestGuestPattern(t *testing.T) {
	pattern := regexp.MustCompile(guestPattern)
	// names are the three of the log of the node, then one of rand.Text.
	names := []string{"4YNHX4AMFIZVUP3E6TXAYL66JY", "X34ZHIFL73S7ZIFFLXELXSONFJ", "CC6GRUAGNXDGVYQMSB5MHTUPDR", rand.Text()}
	for _, directory := range []string{"/", "/root", "/tmp", "/home/guest"} {
		for _, name := range names {
			if file := path.Join(directory, ".aries-guest-"+name); !pattern.MatchString(file) {
				t.Errorf("%s: want a helper file", file)
			}
		}
	}
	for _, file := range []string{
		"//.aries-guest-4YNHX4AMFIZVUP3E6TXAYL66JY", "/etc/.aries-guest-4YNHX4AMFIZVUP3E6TXAYL66JY", "/home/.aries-guest-4YNHX4AMFIZVUP3E6TXAYL66JY",
		"/home/u/x/.aries-guest-4YNHX4AMFIZVUP3E6TXAYL66JY", "/root/x/.aries-guest-4YNHX4AMFIZVUP3E6TXAYL66JY",
		"/.aries-guest-4ynhx4amfizvup3e6txayl66jy", "/.aries-guest-4YNHX4AMFIZVUP3E6TXAYL66", "/.aries-guest-4YNHX4AMFIZVUP3E6TXAYL66JY/x",
	} {
		if pattern.MatchString(file) {
			t.Errorf("%s: want a refused path", file)
		}
	}
}

func TestLateAudit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tool-calls.jsonl")
	sealed := []byte("sealed\n")
	const private = 0600
	for _, text := range []string{"sealed\n", "sealed\nlate\n"} {
		must(t, os.WriteFile(file, []byte(text), private))
		result, err := exec.CommandContext(t.Context(), "sha256sum", file).Output()
		must(t, err)
		if matchesAudit(sealed, result) != (text == string(sealed)) {
			t.Fatal("wrong audit comparison")
		}
	}
	if matchesAudit(sealed, nil) {
		t.Fatal("accepted missing digest")
	}
}

func TestFailedRelease(t *testing.T) {
	releaseErr := errors.New("release unconfirmed")
	stopErr := errors.New("shutdown reported an error")
	for _, absent := range []bool{false, true} {
		var stopped context.Context
		safe, err := failedRelease(releaseErr, func(ctx context.Context) error {
			if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
				t.Fatal("unbounded stop")
			}
			stopped = ctx
			return stopErr
		}, func(ctx context.Context) error {
			if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil || stopped == nil || stopped == ctx {
				t.Fatal("need a fresh absence check after stop")
			}
			if !absent {
				return errors.New("bridge still present")
			}
			return nil
		})
		if safe != absent || !errors.Is(err, releaseErr) || !errors.Is(err, stopErr) {
			t.Fatal(safe, err)
		}
	}
}

func TestAuditControls(t *testing.T) {
	const id = "sandbox"
	records := map[string]bridgekit.ToolCallRecord{}
	for _, x := range check.Cases("routes") {
		records[x.ID] = bridgekit.ToolCallRecord{ContainerID: id, OperationClass: x.Operation, Status: "rejected"}
	}
	if err := audit("routes", id, records, nil); err != nil {
		t.Fatal(err)
	}
	records["unknown"] = bridgekit.ToolCallRecord{}
	if audit("routes", id, records, nil) == nil {
		t.Fatal("accepted unknown route")
	}
	live := bridgekit.ToolCallRecord{ContainerID: id, OperationClass: "exec", Status: "canceled", ExitCode: -1, StdoutBytes: 1}
	records = map[string]bridgekit.ToolCallRecord{"slow": live, "waiting": live}
	if err := audit("release", id, records, nil); err != nil {
		t.Fatal(err)
	}
	live.StdoutBytes = check.SlowBytes
	records["slow"] = live
	if audit("release", id, records, nil) == nil {
		t.Fatal("accepted drained output")
	}
}

func TestGuestAudit(t *testing.T) {
	const id = "sandbox"
	refused := func(prefix string) map[string]bridgekit.ToolCallRecord {
		records := map[string]bridgekit.ToolCallRecord{}
		for _, x := range check.Cases("refused") {
			records[prefix+x.ID] = bridgekit.ToolCallRecord{ContainerID: id, OperationClass: x.Operation, Status: "rejected"}
		}
		return records
	}
	records := map[string]bridgekit.ToolCallRecord{"place-Stat-0": {ContainerID: id, OperationClass: "Stat", Status: "completed"}}
	maps.Copy(records, refused("chmod-"))
	maps.Copy(records, refused("rm-"))
	if err := audit("placement", id, records, nil); err != nil {
		t.Fatal(err)
	}
	// One prefix less, a completed refusal and an exit record are each refused.
	short := map[string]bridgekit.ToolCallRecord{"place-Stat-0": records["place-Stat-0"]}
	maps.Copy(short, refused("chmod-"))
	if audit("placement", id, short, nil) == nil || audit("placement", id, refused("chmod-"), nil) == nil {
		t.Fatal("accepted an incomplete placement audit")
	}
	run := refused("chmod-")
	run["place-Stat-0"] = bridgekit.ToolCallRecord{ContainerID: id, OperationClass: "Stat", Status: "completed"}
	first := check.Cases("refused")[0]
	run["chmod-"+first.ID] = bridgekit.ToolCallRecord{ContainerID: id, OperationClass: first.Operation, Status: "completed"}
	if audit("placement", id, run, nil) == nil {
		t.Fatal("accepted an executed call")
	}
	if audit("placement", id, records, map[string]bridgekit.ToolCallRecord{"x": {}}) == nil {
		t.Fatal("accepted an exit record")
	}
	setpriv := map[string]bridgekit.ToolCallRecord{
		"relative-Stat-0": {ContainerID: id, Status: "rejected"}, "setpriv-Stat-0": {ContainerID: id, Status: "completed"}, "whoami": {ContainerID: id, Status: "completed"},
	}
	if audit("setpriv", id, setpriv, map[string]bridgekit.ToolCallRecord{"whoami": {ExitCode: 0}}) != nil {
		t.Fatal("refused the setpriv audit")
	}
	if audit("setpriv", id, setpriv, nil) == nil || audit("setpriv", id, setpriv, map[string]bridgekit.ToolCallRecord{"whoami": {ExitCode: 1}}) == nil {
		t.Fatal("accepted a helper that did not run as the user")
	}
}

func TestTimedCalls(t *testing.T) {
	file := filepath.Join(t.TempDir(), "kubectl-timed.log")
	// start, end, exit and arguments: two calls of one millisecond and of one second.
	must(t, os.WriteFile(file, []byte(fmt.Sprintf("1000000000 1100000000 0 exec -n aries pod -c runtime -i -- /bin/sh -c upload\n2000000000 3000000000 %d exec -n aries pod -c runtime -- rm -f -- /.aries-guest-X\n", absent)), private))
	calls := timedCalls(t, file)
	if len(calls) != 2 || calls[0].code != 0 || calls[1].code != absent || !strings.Contains(calls[1].args, "rm -f") {
		t.Fatal(calls)
	}
	if got := time.Duration(calls[1].end - calls[1].start); got != time.Second {
		t.Fatal(got)
	}
}

// TestTimedRecordsBeforeTheFirstCall reads the records before the wrapper
// runs. On the node of K4 that read came first and stopped the phase of the
// placement: `open .../kubectl-timed.log: no such file or directory`.
func TestTimedRecordsBeforeTheFirstCall(t *testing.T) {
	_, log := writeTimedKubectl(t, t.TempDir())
	if calls := timedCalls(t, log); len(calls) != 0 {
		t.Fatal(calls)
	}
}

func TestTimedWrapper(t *testing.T) {
	dir := t.TempDir()
	// kubectl stands in for the real one: its first argument is its exit code.
	must(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte("#!/bin/sh\nexit \"$1\"\n"), private))
	wrapper, log := writeTimedKubectl(t, dir)
	// The upload of the placement has the upload script as one argument, on
	// five lines. Its record must be one line.
	const script = "set -C\numask 077\ncat >>\"$1\"\nrm -f -- \"$1\"\nexit 1"
	cmd := exec.CommandContext(t.Context(), wrapper, strconv.Itoa(cantCreate), "exec", "-n", "aries", "pod", "--", "/bin/sh", "-c", script, "sh", "/.aries-guest-X")
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != cantCreate {
		t.Fatalf("wrapper: %v %s", err, errOut.String())
	}
	calls := timedCalls(t, log)
	want := strconv.Itoa(cantCreate) + ` exec -n aries pod -- /bin/sh -c set -C umask 077 cat >>"$1" rm -f -- "$1" exit 1 sh /.aries-guest-X`
	if len(calls) != 1 || calls[0].code != cantCreate || calls[0].args != want {
		t.Fatalf("%d records, want one with the script on one line: %+v", len(calls), calls)
	}
}

// TestPlacementCalls runs the placement of the backend through the wrapper
// of the driver, with standInKubectl as kubectl. The exit codes that the
// wrapper records are the call codes of the fixture. So each code is what
// the backend gives for the answers of one pod, before the node runs. The
// backend of a candidate without the placement is skipped.
func TestPlacementCalls(t *testing.T) {
	for _, row := range []struct {
		pod, refusal, placed string
		calls                []int
	}{
		// The pod of the fixture: the root refuses the directory check, then
		// the home directory and /tmp take the file but cannot run it.
		{"noexec", placementRefusal, "", refusedCalls},
		// The pod with the image user 1000: the root refuses the directory
		// check, $HOME is the root, and /tmp takes the file and runs it.
		{"nonroot", "", "/tmp/", append([]int{notWritable, 0}, stagingCalls...)},
		// The sandbox of the root image: the root takes the file and runs it.
		{"sandbox", "", "/", stagingCalls},
	} {
		t.Run(row.pod, func(t *testing.T) {
			dir := t.TempDir()
			must(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte(standInKubectl), private))
			t.Setenv("POD", row.pod)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			wrapper, log := writeTimedKubectl(t, dir)
			manager, err := k.New(k.Options{Namespace: ns, KubectlPath: wrapper})
			must(t, err)
			backend, ok := any(manager).(guestPlacement)
			if !ok {
				t.Skip("the backend has no guest placement")
			}
			file, err := backend.StageGuest(t.Context(), "pod", []byte("helper"))
			if row.refusal != "" {
				if err == nil || !strings.Contains(err.Error(), row.refusal) {
					t.Fatalf("StageGuest = %q, %v; want %q", file, err, row.refusal)
				}
			} else if err != nil || !strings.HasPrefix(file, row.placed+".aries-guest-") {
				t.Fatalf("StageGuest = %q, %v; want a helper in %s", file, err, row.placed)
			}
			if codes := exitCodes(timedCalls(t, log)); !slices.Equal(codes, row.calls) {
				t.Errorf("exit codes %v, want %v", codes, row.calls)
			}
			// report is the comparison of the node. It runs here on the same records.
			report(t, row.pod, timedCalls(t, log), row.calls, true)
			if row.refusal == "" {
				mark := len(timedCalls(t, log))
				must(t, backend.RemoveGuest(t.Context(), "pod", file))
				if codes := exitCodes(timedCalls(t, log)[mark:]); !slices.Equal(codes, removalCalls) {
					t.Errorf("exit codes of the removal %v, want %v", codes, removalCalls)
				}
				report(t, row.pod+" removal", timedCalls(t, log)[mark:], removalCalls, false)
			}
		})
	}
}

func TestRunProbeReportsControls(t *testing.T) {
	// A control probe that does not pass fails its phase. Only `allow` may not
	// pass: a delay of a policy can refuse it, and the probe of the phase needs
	// the same endpoint.
	failing := func() *exec.Cmd {
		return exec.CommandContext(t.Context(), "/bin/sh", "-c", "exit 1")
	}
	for _, control := range []string{"deny", "listen", "allow"} {
		if err := runProbe(t, failing(), func() {}, control, nil); (err == nil) == (control != "allow") {
			t.Fatalf("%s: error %v", control, err)
		}
	}
}

func TestMountCount(t *testing.T) {
	// A mount table of the pod of the fixture: what runc mounts without
	// execution, then the four volumes, then the tmpfs of the entrypoint on
	// each volume. The volume under /mnt/noexec permits execution.
	const table = `sysfs /sys sysfs rw,nosuid,nodev,noexec,relatime 0 0
proc /proc proc rw,nosuid,nodev,noexec,relatime 0 0
cgroup /sys/fs/cgroup cgroup2 rw,nosuid,nodev,noexec,relatime 0 0
mqueue /dev/mqueue mqueue rw,nosuid,nodev,noexec,relatime 0 0
shm /dev/shm shm rw,nosuid,nodev,noexec,relatime 0 0
/dev/sda3 /tmp ext4 rw,relatime 0 0
/dev/sda3 /mnt/noexec ext4 rw,relatime 0 0
/dev/sda3 /home/guest ext4 rw,relatime 0 0
/dev/sda3 /mnt/exec ext4 rw,relatime 0 0
tmpfs /tmp tmpfs rw,noexec,relatime,mode=1777 0 0
tmpfs /mnt/noexec tmpfs rw,noexec,relatime,mode=0755 0 0
tmpfs /home/guest tmpfs rw,noexec,relatime,mode=1777 0 0
tmpfs /mnt/exec tmpfs rw,relatime,mode=0755 0 0
`
	file := filepath.Join(t.TempDir(), "mounts")
	must(t, os.WriteFile(file, []byte(table), private))
	count := func(script string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", script).Output()
		must(t, err)
		return strings.TrimSpace(string(out))
	}
	// The count of every mount without execution includes what runc mounts.
	if all := count("grep -c noexec " + file); all == strconv.Itoa(len(noexecPoints)) {
		t.Fatal("the count of every mount must be larger: " + all)
	}
	if got := count(mountCount(file, noexecPoints...)); got != strconv.Itoa(len(noexecPoints)) {
		t.Fatalf("mounts without execution on %v: %s", noexecPoints, got)
	}
	// The directory that must permit execution has no such mount.
	if got := count(mountCount(file, execPoint)); got != "0" {
		t.Fatalf("mounts without execution on %s: %s", execPoint, got)
	}
	// A match on the whole line also counts the volume under /mnt/noexec.
	if got := count(fmt.Sprintf(`awk '($2=="/tmp"||$2=="/mnt/noexec"||$2=="/home/guest")&&/noexec/{n++} END{print n+0}' %s`, file)); got != "4" {
		t.Fatalf("the match on the whole line gives %s", got)
	}
	// The exact commands that the local container of the task image ran.
	const noexec = `awk '($2=="/tmp"||$2=="/mnt/noexec"||$2=="/home/guest")&&$4~/noexec/{n++} END{print n+0}' /proc/mounts`
	const exec = `awk '($2=="/mnt/exec")&&$4~/noexec/{n++} END{print n+0}' /proc/mounts`
	if mountCount(procMounts, noexecPoints...) != noexec || mountCount(procMounts, execPoint) != exec {
		t.Fatal(mountCount(procMounts, noexecPoints...), mountCount(procMounts, execPoint))
	}
}
