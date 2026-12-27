package driver

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	wire "github.com/hyscale-lab/aries/internal/app/wiring/bridge"
	"github.com/hyscale-lab/aries/pkg/bridge"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/bridge/testdata/b7/check"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	k "github.com/hyscale-lab/aries/pkg/deployment/kubernetes"
	"github.com/hyscale-lab/aries/pkg/sandbox"
	"google.golang.org/grpc/codes"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	ns        = "aries"
	account   = "aries-bridge"
	backend   = "kubernetes"
	cleanup   = time.Minute
	budget    = 20 * time.Minute
	probeWait = 4 * time.Minute
	evidence  = "bridge exited without finalized evidence"
	testPort  = 8123
	peerExit  = 7
	pair      = 2
	// slowest is the number of the longest calls that each audit reports.
	slowest = 3
	// cleanExit is the exit of a process that ends well.
	cleanExit = 0
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func stop(fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), cleanup)
	defer cancel()
	return fn(ctx)
}
func failedRelease(releaseErr error, shutdown, absent func(context.Context) error) (bool, error) {
	stopErr := stop(shutdown)
	checkErr := stop(absent)
	return checkErr == nil, errors.Join(releaseErr, stopErr, checkErr)
}
func own(t *testing.T, fn func(context.Context) error) {
	t.Cleanup(func() {
		if err := stop(fn); err != nil {
			t.Error(err)
		}
	})
}
func kubectl(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "kubectl", append([]string{"-n", ns}, args...)...)
	cmd.Stderr = os.Stderr
	return cmd
}
func get(t *testing.T, ctx context.Context, args ...string) string {
	t.Helper()
	b, err := kubectl(ctx, append([]string{"get"}, args...)...).Output()
	must(t, err)
	return strings.TrimSpace(string(b))
}
func pod(t *testing.T, ctx context.Context, id, sa, image string) {
	var x struct {
		Metadata struct {
			UID    string
			Labels map[string]string
		}
		Spec struct {
			ServiceAccountName string
			Containers         []struct{ Image string }
		}
		Status struct {
			Phase             string
			ContainerStatuses []struct{ ImageID string }
		}
	}
	must(t, json.Unmarshal([]byte(get(t, ctx, "pod", id, "-o", "json")), &x))
	t.Log(id, x)
	if x.Metadata.UID == "" || x.Status.Phase != "Running" || x.Spec.ServiceAccountName != sa || x.Spec.Containers[0].Image != image || x.Status.ContainerStatuses[0].ImageID == "" {
		t.Fatal("pod identity or state", id)
	}
}
func upload(t *testing.T, ctx context.Context, id string) {
	f, err := os.Open("bin/probe")
	must(t, err)
	defer f.Close()
	h := sha256.New()
	cmd := kubectl(ctx, "exec", "-i", id, "--", "sh", "-ec", `cat >/tmp/probe; chmod 700 /tmp/probe; sha256sum /tmp/probe`)
	cmd.Stdin = io.TeeReader(f, h)
	b, err := cmd.Output()
	must(t, err)
	if !strings.HasPrefix(string(b), fmt.Sprintf("%x ", h.Sum(nil))) {
		t.Fatal("probe upload hash", id)
	}
	t.Log(id, string(b))
}

// callPrefix tells repeated calls of one phase apart in the audit.
var callPrefix string

// tolerated is the one probe phase that may fail without a result: a delay of
// a policy can refuse `allow`. The probe of the phase needs the same endpoint,
// so that failure is not lost. `deny` and `listen` are isolation controls.
var tolerated = map[string]bool{"allow": true}

func probe(t *testing.T, ctx context.Context, id, phase, address string, ready func()) {
	t.Helper()
	sub, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	args := []string{"exec"}
	if ready != nil {
		args = append(args, "-i")
	}
	args = append(args, id, "--", "env", "B7_PHASE="+phase, "B7_ADDR="+address, "B7_KUBECTL=1", "B7_ROOT="+check.Root, "B7_PREFIX="+callPrefix, "/tmp/probe", "-test.v", "-test.timeout="+probeWait.String(), "-test.run=^TestProbe$")
	if err := runProbe(t, kubectl(sub, args...), cancel, phase, ready); err != nil {
		t.Errorf("%s probe failed: %v", phase, err)
	}
}

// runProbe runs one probe and logs its output. With ready, it waits for the
// readiness line of the probe, calls ready, then lets the probe continue.
// cancel stops the process of the probe when the handshake is missing. Without
// ready, the error of a probe that did not pass comes back, unless tolerated.
func runProbe(t *testing.T, cmd *exec.Cmd, cancel context.CancelFunc, phase string, ready func()) error {
	t.Helper()
	if ready == nil {
		cmd.Stdout = os.Stdout
		err := cmd.Run()
		switch {
		case err == nil:
		case tolerated[phase]:
			t.Logf("%s probe did not pass: %v", phase, err)
		default:
			return err
		}
		return nil
	}
	in, err := cmd.StdinPipe()
	must(t, err)
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	defer func() {
		cancel()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()
	scanner := bufio.NewScanner(out)
	triggered := false
	for scanner.Scan() {
		fmt.Println(scanner.Text())
		if scanner.Text() == "B7_READY" && !triggered {
			triggered = true
			ready()
			_, err = io.WriteString(in, "continue\n")
			must(t, err)
			must(t, in.Close())
		}
	}
	must(t, scanner.Err())
	must(t, cmd.Wait())
	if !triggered {
		t.Fatal("no readiness handshake", phase)
	}
	return nil
}

// matrix checks one record for each case of a group, and one exit record for
// each process that started.
func matrix(group, id string, records, exits map[string]bridgekit.ToolCallRecord) error {
	for key, r := range records {
		if r.ContainerID != id {
			return fmt.Errorf("wrong target for %s", key)
		}
	}
	cases := check.Cases(group)
	if len(records) != len(cases) {
		return fmt.Errorf("audit size %d want %d", len(records), len(cases))
	}
	started := 0
	for _, x := range cases {
		r := records[x.ID]
		if r.Status != x.Record() || r.OperationClass != x.Operation {
			return fmt.Errorf("wrong record for %s: %s %s, want %s %s", x.ID, r.OperationClass, r.Status, x.Operation, x.Record())
		}
		if x.Operation == "Start" && x.Want == codes.OK {
			started++
			// Each started process ended with the exit of its case: zero.
			if e := exits[x.ID]; e.OperationClass != exitClass || e.ExitCode != cleanExit {
				return fmt.Errorf("wrong exit record for %s: %s %d", x.ID, e.OperationClass, e.ExitCode)
			}
		}
	}
	if len(exits) != started {
		return fmt.Errorf("exit records %d want %d", len(exits), started)
	}
	return nil
}

func audit(phase, id string, records, exits map[string]bridgekit.ToolCallRecord) error {
	for key, r := range records {
		if r.ContainerID != id {
			return fmt.Errorf("wrong target for %s", key)
		}
	}
	state := func(key, want string) error {
		if records[key].Status != want {
			return fmt.Errorf("wrong status for %s: %s, want %s", key, records[key].Status, want)
		}
		return nil
	}
	switch phase {
	case "routes", "api", "refused", "nonroot", "relative", "place":
		return matrix(phase, id, records, exits)
	case "placement":
		// One call places the helper. Then the refusal group runs twice: once for
		// a file that is not executable, and once for an absent file.
		count := len(check.Cases("place"))
		for _, prefix := range []string{"chmod-", "rm-"} {
			count += len(check.Cases("refused"))
			for _, x := range check.Cases("refused") {
				if r := records[prefix+x.ID]; r.Status != "rejected" || r.OperationClass != x.Operation {
					return fmt.Errorf("wrong record for %s%s: %s %s", prefix, x.ID, r.OperationClass, r.Status)
				}
			}
		}
		if len(records) != count || records["place-Stat-0"].Status != "completed" {
			return fmt.Errorf("placement audit: %d records, want %d; place %s", len(records), count, records["place-Stat-0"].Status)
		}
	case "setpriv":
		// A relative path is refused without the helper. The other two calls run it.
		if len(records) != 3 || len(exits) != 1 || records["relative-Stat-0"].Status != "rejected" || records["setpriv-Stat-0"].Status != "completed" || records["whoami"].Status != "completed" || exits["whoami"].ExitCode != 0 {
			return errors.New("setpriv audit")
		}
	case "guest":
		// The exit records hold the exact byte counts of the two streams.
		for key, want := range map[string]struct {
			code     int
			out, err int64
		}{
			"stderr": {check.PeerExit, int64(len(check.Managed)), int64(len(check.StderrText))},
			"diag":   {check.PipeExit, 0, int64(len(check.DiagText))},
		} {
			r := exits[key]
			if r.OperationClass != exitClass || r.ExitCode != want.code || r.StdoutBytes != want.out || r.StderrBytes != want.err {
				return fmt.Errorf("wrong exit for %s: %d %d %d", key, r.ExitCode, r.StdoutBytes, r.StderrBytes)
			}
		}
		for _, key := range []string{"watch-stream", "watch-deep", "pipe", "reader"} {
			if err := state(key, "canceled"); err != nil {
				return err
			}
		}
		for _, key := range []string{"stderr", "diag", "pty", "victim", "changes", "watcher", "watcher-live", "remove"} {
			if err := state(key, "completed"); err != nil {
				return err
			}
		}
		// Each poll of the queue of the watcher is its own completed call.
		for key, r := range records {
			if (strings.HasPrefix(key, "events-") || strings.HasPrefix(key, "nested-events-")) && r.Status != "completed" {
				return fmt.Errorf("wrong status for %s: %s", key, r.Status)
			}
		}
	case "loss":
		lost, peer := records["lost"], records["peer"]
		if len(records) != pair || lost.Status != "canceled" || lost.ExitCode != -1 || peer.Status != "completed" || peer.ExitCode != peerExit {
			return errors.New("loss audit")
		}
	case "exec":
		for key, state := range map[string]string{"binary": "completed", "stderr": "completed", "pipe": "completed", "pty": "rejected", "missing": "rejected", "late": "failed", "duplicate": "failed", "interrupt": "canceled"} {
			if records[key].Status != state {
				return fmt.Errorf("wrong status for %s: %s", key, records[key].Status)
			}
		}
	case "files":
		for _, key := range []string{"short", "header", "excess", "cancel"} {
			if records[key].Status != "failed" && records[key].Status != "canceled" {
				return fmt.Errorf("missing failed write: %s", key)
			}
		}
	case "release":
		if len(records) != pair || records["slow"].StdoutBytes >= check.SlowBytes {
			return errors.New("stream count or backpressure")
		}
		for _, key := range []string{"slow", "waiting"} {
			r := records[key]
			if r.OperationClass != "exec" || r.Status != "canceled" || r.ExitCode != -1 || r.StdoutBytes <= 0 {
				return fmt.Errorf("wrong cancellation for %s", key)
			}
		}
	}
	if len(exits) != 0 && phase != "guest" && phase != "api" && phase != "place" && phase != "setpriv" {
		return fmt.Errorf("unexpected exit records: %d", len(exits))
	}
	return nil
}
func matchesAudit(data, result []byte) bool {
	digest, _, found := strings.Cut(string(result), " ")
	return found && digest == fmt.Sprintf("%x", sha256.Sum256(data))
}

// exitClass is the operation class of the record of an observed process exit.
const exitClass = "ProcessExit"

func sealed(t *testing.T, file, phase, id string) []byte {
	data, err := os.ReadFile(file)
	must(t, err)
	records := map[string]bridgekit.ToolCallRecord{}
	exits := map[string]bridgekit.ToolCallRecord{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		var r bridgekit.ToolCallRecord
		must(t, json.Unmarshal(scanner.Bytes(), &r))
		if r.ContainerID != id || r.SandboxID != id || r.TaskID != phase {
			t.Fatal("audit binding", r.ToolCallID)
		}
		target := records
		if r.OperationClass == exitClass {
			target = exits
		}
		if _, ok := target[r.ToolCallID]; ok && r.ToolCallID != "" {
			t.Fatal("duplicate ID", r.ToolCallID)
		}
		target[r.ToolCallID] = r
		t.Log("audit", r.ToolCallID, r.OperationClass, r.Status, r.ExitCode, r.StdoutBytes, r.StderrBytes, r.DurationMS)
	}
	must(t, scanner.Err())
	must(t, audit(phase, id, records, exits))
	// The three longest calls show the cost of a start of the helper.
	longest := slices.SortedFunc(maps.Values(records), func(a, b bridgekit.ToolCallRecord) int { return cmp.Compare(b.DurationMS, a.DurationMS) })
	for _, r := range longest[:min(len(longest), slowest)] {
		t.Logf("longest call %s: %d ms", r.ToolCallID, r.DurationMS)
	}
	if len(records) == 0 {
		t.Fatal("empty audit")
	}
	t.Logf("sealed %s sha256=%x", phase, sha256.Sum256(data))
	return data
}

func TestKubernetes(t *testing.T) {
	tag := os.Getenv("B7_RUN")
	if tag == "" {
		t.Skip("requires operator")
	}
	if !regexp.MustCompile(`^b7-[a-z0-9-]+$`).MatchString(tag) || !filepath.IsAbs(os.Getenv("KUBECONFIG")) || strings.Contains(os.Getenv("KUBECONFIG"), ":") || os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		t.Fatal("need isolated host runner kubeconfig and unique tag")
	}
	ctx, cancel := context.WithTimeout(t.Context(), budget)
	t.Cleanup(cancel)
	run := "b7-" + strings.ToLower(rand.Text())
	root, err := os.MkdirTemp(".", run+"-")
	must(t, err)
	t.Log("run", run, "private evidence", root)
	opts := k.Options{Namespace: ns, PodCIDR: os.Getenv("B7_PODS"), ServiceCIDR: os.Getenv("B7_SERVICES")}
	for _, cidr := range []string{opts.PodCIDR, opts.ServiceCIDR} {
		_, _, err := net.ParseCIDR(cidr)
		must(t, err)
	}
	image := "docker.io/library/aries-debian:" + tag
	bridgeImage := "docker.io/library/aries-bridge:" + tag
	const resources = "pods,services,networkpolicies"
	if before := get(t, ctx, resources, "-o", "name"); before != "" {
		t.Fatal("requires empty dedicated namespace", before)
	}
	own(t, func(ctx context.Context) error {
		after := get(t, ctx, resources, "-o", "name")
		if after != "" {
			return fmt.Errorf("residue: %s", after)
		}
		t.Log("no pods, services or policies remain")
		return nil
	})
	manager, err := k.New(opts)
	must(t, err)
	env := manager.NewRunEnvironment(run)
	safe, abort := true, false
	own(t, func(ctx context.Context) error {
		if !safe {
			return errors.New("bridge absence unconfirmed: retained run policy")
		}
		return env.Stop(ctx)
	})
	placement, err := env.Start(ctx)
	must(t, err)
	boxes, err := sandbox.New(sandbox.Options{Deployment: manager, NewEnvironment: env.NewTaskEnvironment, OutputDir: root})
	must(t, err)
	t.Cleanup(func() {
		if err := boxes.Close(); err != nil {
			t.Error(err)
		}
	})
	newPod := func(t *testing.T, role string) string {
		req := deployment.Request{Name: run + "-" + role, Image: image, Placement: placement, Entrypoint: []string{"/bin/sleep"}, Args: []string{"infinity"}, Labels: map[string]string{"aries.component": role, "aries.run": run}}
		id, err := manager.Create(ctx, req)
		if id != "" {
			own(t, func(ctx context.Context) error { return manager.Stop(ctx, id) })
		}
		must(t, err)
		must(t, manager.Validate(ctx, id, req, nil))
		must(t, manager.Start(ctx, id))
		pod(t, ctx, id, "default", image)
		return id
	}
	client := newPod(t, "probe")
	upload(t, ctx, client)
	opts.ServiceAccount = account
	runtime, err := k.New(opts)
	must(t, err)
	launch := wire.Launch(bridgeImage)
	launch.RuntimeBackend = backend
	launch.ResourceMetrics = "unsupported"
	launch.Config.Backend = backend
	launch.Config.BackendEndpoint = ns
	service, err := bridge.NewService(bridge.Options{Runtime: runtime, Launch: launch, RunID: run, Placement: placement, OutputDir: filepath.Join(root, "service"), BridgeType: "hermes-grpc"})
	must(t, err)
	crashed := false
	own(t, func(ctx context.Context) error {
		err := service.Stop(ctx)
		if crashed && err != nil && err.Error() == evidence {
			return nil
		}
		return err
	})
	must(t, service.Start(ctx))
	bridgeID := service.RuntimeID()
	pod(t, ctx, bridgeID, account, bridgeImage)
	version, err := kubectl(ctx, "exec", bridgeID, "--", "kubectl", "version", "--client").Output()
	must(t, err)
	t.Log(string(version))
	if !bytes.Contains(version, []byte("v1.34.3")) {
		t.Fatal("unexpected kubectl")
	}
	// timed reaches the cluster through kubectl-timed, so the record holds each call of a placement.
	timedPath, log := writeTimedKubectl(t, root)
	timed, err := k.New(k.Options{Namespace: ns, KubectlPath: timedPath})
	must(t, err)
	// newService starts a private bridge for the phase that must lose its bridge.
	// Its cleanup is registered before the start, so that it also covers a
	// partial start. The service keeps the error of an unconfirmed release: the
	// condition of the cleanup is the absence of the pod.
	newService := func(t *testing.T, dir string) *bridge.Service {
		t.Helper()
		svc, err := bridge.NewService(bridge.Options{Runtime: runtime, Launch: launch, RunID: run, Placement: placement, OutputDir: filepath.Join(root, dir), BridgeType: "hermes-grpc"})
		must(t, err)
		own(t, func(ctx context.Context) error {
			_ = svc.Stop(ctx)
			if id := svc.RuntimeID(); id != "" && get(t, ctx, "pod", id, "--ignore-not-found", "-o", "name") != "" {
				return errors.New("bridge remains: " + id)
			}
			return nil
		})
		must(t, svc.Start(ctx))
		pod(t, ctx, svc.RuntimeID(), account, bridgeImage)
		return svc
	}
	// The phases after release are new. The last one loses its bridge.
	for _, phase := range []string{"routes", "api", "exec", "files", "loss", "release", "guest", "placement", "setpriv", "nonroot", "crash", "guestloss"} {
		t.Run(phase, func(t *testing.T) {
			phaseImage := image
			if phase == "nonroot" {
				phaseImage = "docker.io/library/aries-debian-nonroot:" + tag
			}
			// helper is true for a phase that must show the helper file of its grant.
			helper := phase == "api" || phase == "guest" || phase == "placement" || phase == "setpriv" || phase == "nonroot"
			live, err := boxes.Start(ctx, core.SandboxRequest{RunID: run, TaskID: phase, Environment: core.Environment{Image: phaseImage, Workdir: check.Root, ExecUser: check.ExecUser(phase), Services: core.TaskServices{SearchPort: testPort}}})
			must(t, err)
			box := live.(*sandbox.Sandbox)
			id := box.ContainerID()
			own(t, func(ctx context.Context) error {
				if !safe {
					return fmt.Errorf("bridge absence unconfirmed: retained isolated sandbox %s", id)
				}
				if err := boxes.Stop(ctx, live); err != nil {
					return err
				}
				for _, kind := range []string{"pod", "service", "networkpolicy"} {
					if get(t, ctx, kind, id, "--ignore-not-found", "-o", "name") != "" {
						return fmt.Errorf("%s remains: %s", kind, id)
					}
				}
				t.Log("sandbox, service and policy absent", id)
				return nil
			})
			d, err := box.ExportBridgeTarget()
			must(t, err)
			must(t, manager.ValidateBridgeTarget(ctx, d))
			pod(t, ctx, id, "default", phaseImage)
			policy := get(t, ctx, "networkpolicies", "-o", "jsonpath={range .items[*]}{.metadata.name}{\" \"}{.spec}{\"\\n\"}{end}")
			t.Log(policy)
			if !strings.Contains(policy, id) || !strings.Contains(policy, "aries-run-") || !strings.Contains(policy, "bridge") {
				t.Fatal("missing policy")
			}
			// -x prints each line to stderr, so that a failed line is in the evidence.
			shell := func(script string) string {
				r, err := box.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-xec", script}})
				must(t, err)
				if r.ExitCode != 0 {
					t.Fatal("fixture", r.ExitCode, r.Stderr)
				}
				return r.Stdout
			}
			// fixture runs a script as the image user, as the setup of a task does.
			fixture := func(script string) string {
				t.Helper()
				r, err := manager.Exec(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-xec", script}})
				must(t, err)
				if r.ExitCode != 0 {
					t.Fatal("fixture", r.ExitCode, r.Stderr)
				}
				return strings.TrimSpace(r.Stdout)
			}
			if check.ExecUser(phase) == "" {
				t.Log(shell(`for cmd in bash sh tar stat cat readlink chmod wc setpriv getent id; do command -v "$cmd"; done; test "$(id -u)" = 0; getent passwd root`))
			} else {
				// The identity of the grant: the user of the image, its home, and the
				// account of the execution user.
				uid := strings.TrimSuffix(check.User(phase), ":")
				t.Log("image user", fixture(`id -u; echo "HOME=[$HOME]"; getent passwd `+uid+` || echo "no account entry"`))
				if phase == "nonroot" {
					// A legacy command with the execution user starts through setpriv.
					r, err := manager.Exec(ctx, id, core.Command{Path: "/usr/bin/id", User: check.ExecUser(phase)})
					must(t, err)
					t.Logf("setpriv for user %s in the pod of the image user: exit %d, stdout %q, stderr %q", check.ExecUser(phase), r.ExitCode, r.Stdout, r.Stderr)
					if r.ExitCode != setprivExit {
						t.Errorf("setpriv exit %d, want %d", r.ExitCode, setprivExit)
					}
				}
			}
			const snapshot = `cd /work; find . -printf '%p %i %m %s\n' | sort; sha256sum data alias c1 c2`
			var before string
			if phase == "routes" {
				shell(`cd /work; printf abcdef >data; ln data alias; chmod 0640 data; printf A >c1; printf BC >c2; mkdir dir`)
				before = shell(snapshot)
			}
			if seeded(phase) {
				fixture("cd " + check.Root + "; " + check.Seed)
			}
			if phase == "placement" {
				placementChecks(t, ctx, run, image, id, log, manager, timed)
			}
			if helper {
				// No call of the grant reached the sandbox, so no helper file exists.
				helperFiles(t, fixture, 0)
			}
			if phase == "guestloss" {
				// This phase must lose the transport of a live helper attachment, so
				// it has its own bridge.
				svc := newService(t, "service-loss")
				bid := svc.RuntimeID()
				loss, err := svc.NewSession(root)
				must(t, err)
				ep, err := loss.Start(ctx, live)
				must(t, err)
				t.Log("READY", phase, bid, id, ep.Address)
				probe(t, ctx, client, "allow", ep.Address, nil)
				probe(t, ctx, client, phase, ep.Address, func() { cut(t, ctx, bid) })
				// The bridge cannot confirm the release after the loss. The product
				// then stops the bridge and proves its absence before the sandbox goes.
				err = stop(loss.Stop)
				if err == nil || !strings.Contains(err.Error(), unconfirmed) {
					t.Fatal("want an unconfirmed release", err)
				}
				t.Log("release after the transport loss:", err)
				if err := stop(svc.Stop); err != nil {
					t.Log("bridge stop after the unconfirmed release:", err)
				}
				if get(t, ctx, "pod", bid, "--ignore-not-found", "-o", "name") != "" {
					t.Fatal("bridge remains", bid)
				}
				t.Log("bridge absent after the unconfirmed release", bid)
				t.Log("sandbox after the loss, for the record:", fixture("ls -a "+check.Root+"; find / -maxdepth 1 -name '.aries-guest-*' 2>/dev/null"))
				return
			}
			s, err := service.NewSession(root)
			must(t, err)
			var releaseErr error
			own(t, func(ctx context.Context) error {
				if releaseErr == nil {
					releaseErr = s.Stop(ctx)
				}
				if releaseErr == nil || crashed && releaseErr.Error() == evidence {
					return nil
				}
				abort = true
				var failure error
				safe, failure = failedRelease(releaseErr, service.Stop, func(ctx context.Context) error {
					out, err := kubectl(ctx, "get", "pod", bridgeID, "--ignore-not-found", "-o", "name").Output()
					if err != nil {
						return err
					}
					if len(bytes.TrimSpace(out)) != 0 {
						return fmt.Errorf("bridge remains: %s", bridgeID)
					}
					t.Log("bridge absent after failed release", bridgeID)
					return nil
				})
				return failure
			})
			ep, err := s.Start(ctx, live)
			must(t, err)
			t.Log("READY", phase, bridgeID, id, ep.Address)
			probe(t, ctx, client, "allow", ep.Address, nil)
			if phase == "routes" {
				upload(t, ctx, id)
				probe(t, ctx, id, "deny", ep.Address, nil)
				address, err := manager.TaskAddress(ctx, id, testPort+1)
				must(t, err)
				probe(t, ctx, id, "listen", address, func() { probe(t, ctx, client, "deny", address, nil) })
			}
			if phase == "crash" {
				must(t, stop(func(ctx context.Context) error { return runtime.Stop(ctx, bridgeID) }))
				crashed = true
				if get(t, ctx, "pod", bridgeID, "--ignore-not-found", "-o", "name") != "" {
					t.Fatal("bridge remains")
				}
				for _, fn := range []func(context.Context) error{s.Stop, s.Stop, service.Stop} {
					err := stop(fn)
					if err == nil || err.Error() != evidence {
						t.Fatal("expected evidence failure", err)
					}
					t.Log(err)
				}
				return
			}
			var sealedData []byte
			release := func() {
				started := time.Now()
				releaseErr = stop(s.Stop)
				must(t, releaseErr)
				// The release signal of the helper is the end of its input through kubectl.
				t.Log("RELEASED", phase, "after", time.Since(started).Round(time.Millisecond))
				if helper && time.Since(started) >= helperBound {
					t.Errorf("the release took %s: the helper did not read the end of its input", time.Since(started))
				}
				sealedData = sealed(t, ep.LogPaths[0], phase, id)
			}
			switch phase {
			case "release":
				harness := newPod(t, "harness")
				upload(t, ctx, harness)
				probe(t, ctx, harness, "allow", ep.Address, nil)
				probe(t, ctx, client, phase, ep.Address, func() {
					must(t, stop(func(ctx context.Context) error { return manager.Stop(ctx, harness) }))
					t.Log("harness stopped")
					release()
				})
			case "placement":
				// The grant places its helper at its first call. The driver then makes
				// the file unusable in two ways, and each procedure that starts the
				// helper refuses before any event.
				probe(t, ctx, client, "place", ep.Address, nil)
				path := strings.TrimSpace(helperFiles(t, fixture, 1))
				fixture("chmod 644 " + path)
				callPrefix = "chmod-"
				probe(t, ctx, client, "refused", ep.Address, nil)
				fixture("rm -f -- " + path)
				callPrefix = "rm-"
				probe(t, ctx, client, "refused", ep.Address, nil)
				callPrefix = ""
				release()
			case "setpriv":
				probe(t, ctx, client, "relative", ep.Address, nil)
				// A relative path without a home reaches no sandbox.
				helperFiles(t, fixture, 0)
				probe(t, ctx, client, phase, ep.Address, nil)
				helperFiles(t, fixture, 1)
				release()
			default:
				probe(t, ctx, client, phase, ep.Address, nil)
				if helper {
					helperFiles(t, fixture, 1)
				}
				release()
			}
			probe(t, ctx, client, "deny", ep.Address, nil)
			if before != "" {
				after := shell(snapshot)
				if after != before {
					t.Fatal("rejected operation changed fixture", before, after)
				}
				t.Log("unchanged", after)
			}
			if phase == "loss" && shell("cat /work/invocations") != "start\n" {
				t.Fatal("launch count")
			}
			if phase == "files" {
				shell("cd /work; " + check.Durable)
				t.Log("old bytes, mode and inode retained; no staging after release")
			}
			if helper {
				// No helper file, no helper process and no transfer stage stays after the release.
				helperFiles(t, fixture, 0)
				fixture(check.NoHelper)
				fixture("cd " + check.Root + "; set -- .aries-transfer-*; test ! -e \"$1\"")
				t.Log("helper file, helper process and transfer stages are absent after the release")
			}
			switch phase {
			case "api":
				fixture("cd " + check.Root + "; " + check.AfterAPI)
				t.Log("AfterAPI holds: the files have the state that the executed calls leave")
			case "guest":
				fixture("cd " + check.Root + "; " + check.AfterGuest)
				// The child that waited for input wrote this file when the
				// helper closed its input: the end of the input went through kubectl.
				t.Log("reader.done is present: the child that waited for input read the end of its input")
			}
			remote := filepath.Join(launch.Config.OutputDir, d.SandboxID, "tool-calls.jsonl")
			after, err := kubectl(ctx, "exec", bridgeID, "--", "sha256sum", remote).Output()
			must(t, err)
			if !matchesAudit(sealedData, after) {
				t.Fatal("bridge audit digest differs from sealed copy")
			}
			t.Log("bridge audit digest matches sealed copy after endpoint withdrawal")
		})
		if abort {
			t.Fatal("stopped trials after failed release")
		}
	}
}
