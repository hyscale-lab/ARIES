// Command native-fix-git replays one bound ARIES occurrence on a stock AgentENV guest.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	bridge "github.com/hyscale-lab/aries/pkg/bridge/grpc"
	v1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/replay"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const digest = "29db4f56e5adafe6c4576d3adca256c012815c0c365d187a8ab721ba75f0e8ee"
const base = "01a22455-0a94-7912-bf3b-bd186f549bf7"
const rev = "7131e4375048a0e408a8fb404b5f499d726b695b"

func run(ctx context.Context) error {
	var l lifecycle
	var source, runtimePin, parentPin string
	var evidence bool
	var dependency bool
	var checkpoint bool
	var arm, ledger string
	var control string
	var artifact, failure string
	var failBeforeS2 bool
	var timeout time.Duration
	flag.StringVar(&source, "source", "", "private source occurrence")
	flag.StringVar(&runtimePin, "runtime-sha256", "", "trusted recording runtime metadata SHA-256")
	flag.StringVar(&parentPin, "parent-sha256", "", "trusted parent result SHA-256")
	flag.BoolVar(&evidence, "complete-evidence", false, "collect completed outcome drift; retain all raw comparisons")
	flag.BoolVar(&dependency, "source-dependency", false, "require the bound write 12 acknowledgement before dispatching call 13; requires -complete-evidence")
	flag.StringVar(&l.helper, "helper", "", "stock checkpoint.py")
	flag.StringVar(&l.service, "service", "", "private AgentENV service directory")
	flag.StringVar(&l.url, "url", "", "namespace-local AgentENV URL")
	flag.StringVar(&l.dir, "out", "", "new private attempt directory")
	flag.DurationVar(&timeout, "call-timeout", 20*time.Minute, "managed caller RPC deadline, including admission wait")
	flag.BoolVar(&checkpoint, "checkpoint", false, "checkpoint after source sequence 2")
	flag.StringVar(&arm, "session-arm", "", "whole-session comparator: stock or e1")
	flag.StringVar(&ledger, "boundary-ledger", "", "frozen fix-git T1 ledger")
	flag.StringVar(&control, "positive-control", "", "opt in to the isolated-noatime-single-caller fixture")
	flag.StringVar(&artifact, "artifact-control", "", "separate session-artifact-v1 mechanism control")
	flag.StringVar(&failure, "artifact-failure", "", "inject before-s2 or after-save-s2 in the artifact control")
	flag.BoolVar(&failBeforeS2, "control-fail-before-s2", false, "inject a pre-publication failure in the separate control")
	flag.Parse()
	if artifact != "" && (artifact != "session-artifact-v1" || control != "" || failBeforeS2 || arm != "" || ledger != "" || checkpoint || evidence || dependency) || failure != "" && (artifact == "" || failure != "before-s2" && failure != "after-save-s2") {
		return errors.New("mixed or invalid session artifact control")
	}
	if failBeforeS2 && control == "" {
		return errors.New("failure injection requires a control")
	}
	if control != "" && (control != "isolated-noatime-single-caller" || arm != "" || checkpoint || ledger != "" || evidence || dependency) {
		return errors.New("invalid or mixed fixture contract")
	}
	// The stock provider has no qualified lifetime admission or observer guard.
	// A command-line declaration cannot grant this authority.
	if control != "" {
		return errors.New("no enforced fixture admission and observer guard")
	}
	if arm != "" && (arm != "stock" && arm != "e1" || !evidence || !dependency || checkpoint || ledger == "") || arm == "" && ledger != "" {
		return errors.New("session arms require stock or e1, frozen ledger, complete evidence, source dependency and no legacy checkpoint")
	}
	if dependency && !evidence {
		return errors.New("-source-dependency requires -complete-evidence")
	}
	u, err := url.Parse(l.url)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || timeout <= 0 || !filepath.IsAbs(l.helper) || !filepath.IsAbs(l.service) || !filepath.IsAbs(l.dir) {
		return errors.New("invalid service, helper, deadline or attempt path")
	}
	g := &guest{url: l.url, client: newClient()}
	l.snapshot, l.g = base, g
	task := core.Task{ID: "fix-git", Environment: core.Environment{Image: "alexgshaw/fix-git:20260403", Workdir: g.Workdir()}}
	plan, err := bridge.LoadReplaySource(source, task, "terminalbench2", map[string]string{"revision": rev})
	if err != nil {
		return err
	}
	if !boundReceipts(plan, runtimePin, parentPin) || plan.RecordingSHA256 != digest || plan.OriginType != "aries" || plan.SourceTaskID != g.TaskID() || plan.SourceRunID != "20261128T224401.460583285Z-hermes-tb2-fix-git-grpc-deepseek" || len(plan.Calls) != 17 || plan.FinalWait != 7698367096 {
		return errors.New("source binding differs")
	}
	if plan.Calls[0].Sequence != 1 || plan.Calls[1].Sequence != 2 || plan.Calls[2].Sequence != 3 {
		return errors.New("source checkpoint boundary differs")
	}
	var campaign *campaign
	if arm != "" {
		campaign, err = loadCampaign(ledger, arm, plan, &l)
		if err != nil {
			return err
		}
	}
	if err := os.Mkdir(l.dir, 0700); err != nil {
		return err
	}
	if campaign != nil {
		if err := os.WriteFile(filepath.Join(l.dir, "boundary-ledger.json"), campaign.ledger, 0600); err != nil {
			return err
		}
	}
	if artifact != "" {
		branch, err := os.Open(l.dir)
		if err != nil {
			return err
		}
		defer branch.Close()
		if err = syscall.Flock(int(branch.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return errors.New("fixture branch already has an owner")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+5*time.Minute)
	defer cancel()
	r, err := l.invoke(ctx, "initial")
	if err != nil {
		return err
	}
	if err := l.bind(ctx, r); err != nil {
		return err
	}
	if artifact != "" {
		return l.artifactControl(ctx, failure)
	}
	log := logrus.New()
	log.SetOutput(io.Discard)
	m, err := bridge.New(bridge.Options{SandboxID: "fix-git", OutputDir: l.dir, Logger: log, CaptureReplay: true, OmitRawLog: true, ResolveListen: func(context.Context) (core.BridgeListen, error) { return core.BridgeListen{BindHost: "127.0.0.1"}, nil }})
	if err != nil {
		return err
	}
	ep, err := m.StartTarget(ctx, g)
	if err != nil {
		return err
	}
	defer m.Stop(context.Background())
	var action func(context.Context) error
	if checkpoint {
		action = l.cycle
	}
	o := observer{ctx: ctx, g: newGate(action), campaign: campaign}
	if dependency {
		o.write12 = make(chan struct{})
	}
	o.g.schedule(plan.Calls)
	cc, err := grpc.NewClient(ep.Address, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithNoProxy(), grpc.WithDisableRetry(), grpc.WithStatsHandler(&o), grpc.WithUnaryInterceptor(o.unary), grpc.WithStreamInterceptor(o.stream), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(bridge.MaxMessageBytes), grpc.MaxCallSendMsgSize(bridge.MaxMessageBytes)))
	if err != nil {
		return err
	}
	defer cc.Close()
	cc.Connect()
	for {
		s := cc.GetState()
		if s == connectivity.Ready {
			break
		}
		if !cc.WaitForStateChange(ctx, s) {
			return ctx.Err()
		}
	}
	start := time.Now()
	plan.ReplayAt = &start
	l.wake = start.Add(plan.Calls[2].StartOffset)
	o.g.due = l.wake
	var runErr error
	client := v1.NewSandboxClient(cc)
	wire := make(map[uint64]string)
	if evidence {
		runErr = bridge.ReplayEvidence(ctx, timeout, client, plan, func(n uint64, h string) {
			o.mu.Lock()
			defer o.mu.Unlock()
			wire[n] = h
			if campaign != nil {
				campaign.receipt(ctx, int(n), h)
			}
			if dependency && n == 12 {
				o.writeReceipt(h)
			}
		})
	} else {
		runErr = bridge.ReplayCalls(ctx, timeout, client, plan)
	}
	end := time.Now()
	closeErr := cc.Close()
	stopErr := m.Stop(context.Background())
	// Join a checkpoint in progress even when the scheduled caller times out.
	if checkpoint {
		o.g.mu.Lock()
		launched := o.g.before[1] && o.g.before[2]
		o.g.mu.Unlock()
		if launched {
			if runErr != nil {
				cancel()
			}
			<-o.g.opened
			runErr = errors.Join(runErr, o.g.err)
		}
	}
	rows, auditErr := replay.NativeEvidence(ep.LogPaths[0], plan)
	if evidence {
		o.mu.Lock()
		for i := range rows {
			r := &rows[i]
			r.CallerSHA256 = wire[r.Sequence]
			if r.CallerSHA256 == "" || r.CallerSHA256 != r.ActualSHA256 {
				auditErr = errors.Join(auditErr, fmt.Errorf("sequence %d: missing or inconsistent caller receipt", r.Sequence))
			}
		}
		o.mu.Unlock()
	}
	auditStatus := "available"
	if auditErr != nil {
		auditStatus = "incomplete"
	}
	responses := map[string]any{"status": auditStatus, "calls": rows}
	o.mu.Lock()
	calls := o.calls
	o.mu.Unlock()
	summary := map[string]any{"source_run": plan.SourceRunID, "source_occurrence": plan.SourceTaskID, "recording_sha256": digest, "base_snapshot": base, "last_snapshot": l.snapshot, "start_unix_ns": start.UnixNano(), "caller_end_unix_ns": end.UnixNano(), "final_wait_ns": plan.FinalWait, "checkpoint": checkpoint, "call_timeout_ns": timeout, "timing": calls[1:], "responses": responses, "native_verifier": "not_run", "source_evaluation": plan.Evaluation, "caller_succeeded": runErr == nil, "bridge_revoked": stopErr == nil}
	summary["checkpoint_status"] = o.g.state
	if campaign != nil {
		o.mu.Lock()
		summary["session_arm"] = arm
		summary["boundary_ledger_sha256"] = ledgerDigest
		summary["groups"] = campaign.Groups
		summary["ungrouped"] = campaign.Ungrouped
		summary["dispatch_parent_by_sequence"] = campaign.from[1:]
		for _, row := range campaign.Groups {
			if row.Decision.Action != "stay-live" {
				runErr = errors.Join(runErr, errors.New("incomplete whole-session boundary evidence"))
				break
			}
		}
		o.mu.Unlock()
	}
	summary["runtime_sha256"] = plan.RuntimeSHA256
	summary["parent_sha256"] = plan.ParentSHA256
	summary["complete_evidence"] = evidence
	summary["dispatch_mode"] = "canonical"
	if dependency {
		summary["dispatch_mode"] = "source-dependency-12-to-13"
		ok := confirmedPOST(rows)
		summary["source_dependency_post_confirmed"] = ok
		if !ok {
			runErr = errors.Join(runErr, errors.New("source dependency: call 13 did not confirm POST"))
		}
	}
	equal := auditErr == nil
	for _, row := range rows {
		if row.Comparison != "matched" {
			equal = false
		}
	}
	summary["docker_exact_match"] = equal
	if checkpoint && o.g.state != "restored" {
		runErr = errors.Join(runErr, errors.New("checkpoint opportunity did not complete"))
	}
	if !evidence && !equal {
		runErr = errors.Join(runErr, errors.New("strict Docker reproduction failed"))
	}
	err = errors.Join(runErr, closeErr, stopErr, auditErr, ctx.Err())
	if g.quarantined.Load() {
		err = errors.Join(err, errors.New("guest process termination unconfirmed"))
	}
	summary["quarantined"] = err != nil
	summary["first_guest_quarantine_cause"] = g.firstCause.Load()
	summary["eligible_for_native_verifier"] = err == nil
	attemptErr := err
	body, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	err = os.WriteFile(filepath.Join(l.dir, "result.json"), body, 0600)
	if err != nil || attemptErr != nil {
		return errors.Join(attemptErr, err)
	}
	return os.WriteFile(filepath.Join(l.dir, "final-sandbox-id"), []byte(g.sandbox+"\n"), 0600)
}
func boundReceipts(p replay.Plan, runtime, parent string) bool {
	return len(runtime) == 64 && len(parent) == 64 && p.RuntimeSHA256 == runtime && p.ParentSHA256 == parent
}

// This exact response contains the independently verified POST file digest.
// Match the complete reply, including all other output; do not normalize it.
func confirmedPOST(rows []replay.EvidenceRow) bool {
	const postResponse = "4c2cccd8bcf630486fb1725030590effa9899c10ec1a3d91ba1fe9721e477d26"
	for _, r := range rows {
		if r.Sequence == 13 {
			return r.Operation == "Exec" && r.Comparison == "matched" && r.ExpectedSHA256 == postResponse && r.CallerSHA256 == postResponse && r.ActualSHA256 == postResponse
		}
	}
	return false
}
func main() {
	syscall.Umask(0077)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
