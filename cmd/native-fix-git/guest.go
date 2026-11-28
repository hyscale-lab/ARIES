package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/metadata"
)

// The lifecycle owner changes this binding only between fully drained RPCs.
type guest struct {
	url, sandbox, token string
	client              *http.Client
	quarantined         atomic.Bool
	firstCause          atomic.Pointer[quarantineCause]
}

type quarantineCause struct {
	MonotonicNS int64  `json:"host_monotonic_ns,omitempty"`
	Sequence    int    `json:"source_sequence"`
	Operation   string `json:"operation"`
	Phase       string `json:"phase"`
	HTTPStatus  int    `json:"http_status,omitempty"`
	ExitCode    *int   `json:"exit_code,omitempty"`
	Context     string `json:"context,omitempty"`
}
type envdStatus int

func (s envdStatus) Error() string     { return fmt.Sprintf("envd HTTP %d", s) }
func (g *guest) ContainerID() string   { return g.sandbox }
func (g *guest) ContainerName() string { return "fix-git" }
func (g *guest) RunID() string         { return "native-fix-git" }
func (g *guest) TaskID() string        { return "fix-git-001" }
func (g *guest) Workdir() string       { return "/app/personal-site" }

func (g *guest) request(ctx context.Context, method string, payload any, stream bool) (*http.Response, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	typ := "application/json"
	if stream {
		h := make([]byte, 5)
		binary.BigEndian.PutUint32(h[1:], uint32(len(b)))
		b = append(h, b...)
		typ = "application/connect+json"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", g.url+"/process.Process/"+method, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", typ)
	req.Header.Set("Connect-Protocol-Version", "1")
	if deadline, ok := ctx.Deadline(); ok {
		req.Header.Set("Connect-Timeout-Ms", strconv.FormatInt(max(1, time.Until(deadline).Milliseconds()), 10))
	}
	req.Header.Set("x-agentenv-sandbox-id", g.sandbox)
	req.Header.Set("x-agentenv-target-port", "49983")
	req.Header.Set("X-Access-Token", g.token)
	req.SetBasicAuth("root", "")
	res, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, envdStatus(res.StatusCode)
	}
	return res, nil
}
func (g *guest) input(ctx context.Context, method string, payload any) error {
	res, err := g.request(ctx, method, payload, false)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var ack struct{}
	return json.NewDecoder(res.Body).Decode(&ack)
}
func (g *guest) ExecStream(ctx context.Context, c core.Command, in io.Reader, out, stderr io.Writer) (core.CommandResult, error) {
	return g.exec(ctx, "exec", c, in, out, stderr)
}
func (g *guest) exec(ctx context.Context, op string, c core.Command, in io.Reader, out, stderr io.Writer) (result core.CommandResult, failure error) {
	bad := core.CommandResult{ExitCode: -1}
	if g.quarantined.Load() {
		return bad, errors.New("guest quarantined")
	}
	if c.User != "" || len(c.Stdin) != 0 {
		return bad, errors.New("unsupported command defaults")
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	// The unary Exec request already contains bounded stdin. Check for EOF before submission.
	var data []byte
	var err error
	if in != nil {
		data, err = io.ReadAll(io.LimitReader(in, 64<<20+1))
		if err != nil || len(data) > 64<<20 {
			return bad, errors.New("invalid or oversized input")
		}
	}
	p := map[string]any{"cmd": c.Path, "args": c.Args, "cwd": c.Dir, "envs": c.Env}
	md, _ := metadata.FromIncomingContext(ctx)
	n := 0
	if ids := md.Get("aries-replay-source-sequence"); len(ids) == 1 {
		n, _ = strconv.Atoi(ids[0])
	}
	phase := "start"
	var endCode *int
	record := func(phase string, err error, code *int) {
		cause := &quarantineCause{Sequence: n, Operation: op, Phase: phase, ExitCode: code}
		var ts unix.Timespec
		if unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts) == nil {
			cause.MonotonicNS = ts.Nano()
		}
		var status envdStatus
		if errors.As(err, &status) {
			cause.HTTPStatus = int(status)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			cause.Context = "canceled"
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cause.Context = "deadline"
		}
		g.firstCause.CompareAndSwap(nil, cause)
		g.quarantined.Store(true)
	}
	confirmed := false
	defer func() {
		if !confirmed {
			record(phase, failure, endCode)
		}
	}()
	res, err := g.request(ctx, "Start", map[string]any{"process": p, "stdin": len(data) > 0}, true)
	if err != nil {
		return bad, err
	}
	defer res.Body.Close()
	phase = "content_type"
	if typ, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); typ != "application/connect+json" {
		return bad, errors.New("unexpected envd response type")
	}
	var started bool
	var inputDone chan error
	inputCtx, cancelInput := context.WithCancel(ctx)
	defer func() {
		cancelInput()
		if inputDone != nil {
			<-inputDone
		}
	}()
	for {
		phase = "frame_header"
		var h [5]byte
		if _, err := io.ReadFull(res.Body, h[:]); err != nil {
			return bad, err
		}
		n := binary.BigEndian.Uint32(h[1:])
		if h[0] != 0 || n > 16<<20 {
			return bad, errors.New("missing process exit or invalid envd frame")
		}
		body := make([]byte, n)
		phase = "frame_body"
		if _, err := io.ReadFull(res.Body, body); err != nil {
			return bad, err
		}
		var m struct {
			Event struct {
				Start *struct{ PID uint32 }
				Data  *struct{ Stdout, Stderr *[]byte }
				End   *struct {
					Exited   bool
					ExitCode int
					Error    string
				}
				Keepalive *struct{}
			}
		}
		if err := json.Unmarshal(body, &m); err != nil {
			return bad, err
		}
		e := m.Event
		phase = "event"
		switch {
		case e.Start != nil && !started && e.Start.PID > 0:
			started = true
			if len(data) > 0 {
				inputDone = make(chan error, 1)
				ch := inputDone
				pid := map[string]uint32{"pid": e.Start.PID}
				go func() {
					var err error
					inputPhase := "send_input"
					for len(data) > 0 && err == nil {
						n := min(32768, len(data))
						err = g.input(inputCtx, "SendInput", map[string]any{"process": pid, "input": map[string][]byte{"stdin": data[:n]}})
						data = data[n:]
					}
					if err == nil {
						inputPhase = "close_stdin"
						err = g.input(inputCtx, "CloseStdin", map[string]any{"process": pid})
					}
					if err != nil {
						if inputCtx.Err() == nil {
							record(inputPhase, err, nil)
						}
						res.Body.Close()
					}
					ch <- err
				}()
			}
		case !started:
			return bad, errors.New("envd did not confirm process start")
		case e.Data != nil:
			phase = "output"
			switch {
			case e.Data.Stdout != nil && e.Data.Stderr == nil:
				_, err = out.Write(*e.Data.Stdout)
			case e.Data.Stderr != nil && e.Data.Stdout == nil:
				_, err = stderr.Write(*e.Data.Stderr)
			default:
				return bad, errors.New("ambiguous envd output")
			}
			if err != nil {
				return bad, err
			}
		case e.End != nil:
			phase = "process_end"
			endCode = &e.End.ExitCode
			ordinaryNonzero := e.End.ExitCode > 0 && e.End.Error == "exit status "+strconv.Itoa(e.End.ExitCode)
			if !e.End.Exited || e.End.ExitCode < 0 || e.End.ExitCode > 255 || e.End.Error != "" && !ordinaryNonzero {
				return bad, errors.New("abnormal guest exit")
			}
			if inputDone != nil {
				err = <-inputDone
				inputDone = nil
				if err != nil {
					return bad, err
				}
			}
			confirmed = true
			return core.CommandResult{ExitCode: e.End.ExitCode}, nil
		case e.Keepalive != nil:
		default:
			return bad, errors.New("unexpected envd event")
		}
	}
}
