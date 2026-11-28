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
	var source string
	var checkpoint bool
	var timeout time.Duration
	flag.StringVar(&source, "source", "", "private source occurrence")
	flag.StringVar(&l.helper, "helper", "", "stock checkpoint.py")
	flag.StringVar(&l.service, "service", "", "private AgentENV service directory")
	flag.StringVar(&l.url, "url", "", "namespace-local AgentENV URL")
	flag.StringVar(&l.dir, "out", "", "new private attempt directory")
	flag.DurationVar(&timeout, "call-timeout", 20*time.Minute, "managed caller RPC deadline, including admission wait")
	flag.BoolVar(&checkpoint, "checkpoint", false, "checkpoint after source sequence 2")
	flag.Parse()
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
	if plan.RecordingSHA256 != digest || plan.OriginType != "aries" || plan.SourceTaskID != g.TaskID() || plan.SourceRunID != "20261128T224401.460583285Z-hermes-tb2-fix-git-grpc-deepseek" || len(plan.Calls) != 17 || plan.FinalWait != 7698367096 {
		return errors.New("source binding differs")
	}
	for i, c := range plan.Calls {
		if c.Sequence != uint64(i+1) {
			return errors.New("source admission order differs")
		}
	}
	if err := os.Mkdir(l.dir, 0700); err != nil {
		return err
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
	o := observer{ctx: ctx, g: newGate(action)}
	for i := range o.ended {
		o.ended[i] = make(chan struct{})
	}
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
	runErr := bridge.ReplayCalls(ctx, timeout, v1.NewSandboxClient(cc), plan)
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
	responses := replay.ReadResponses(ep.LogPaths[0], plan, log)
	o.mu.Lock()
	calls := o.calls
	o.mu.Unlock()
	summary := map[string]any{"source_run": plan.SourceRunID, "source_occurrence": plan.SourceTaskID, "recording_sha256": digest, "base_snapshot": base, "last_snapshot": l.snapshot, "start_unix_ns": start.UnixNano(), "caller_end_unix_ns": end.UnixNano(), "final_wait_ns": plan.FinalWait, "checkpoint": checkpoint, "call_timeout_ns": timeout, "timing": calls[1:], "responses": responses, "native_verifier": "not_run", "source_evaluation": plan.Evaluation, "caller_succeeded": runErr == nil, "bridge_revoked": stopErr == nil}
	body, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	err = os.WriteFile(filepath.Join(l.dir, "result.json"), body, 0600)
	if responses.Status != "available" || len(responses.Calls) != 17 {
		err = errors.Join(err, errors.New("incomplete canonical audit"))
	}
	return errors.Join(runErr, closeErr, stopErr, err)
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
