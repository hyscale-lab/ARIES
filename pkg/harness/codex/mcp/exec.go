package mcp

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type execArgs struct {
	Script     *string `json:"script,omitempty" jsonschema:"Start a new command in the sandbox workdir."`
	SessionID  *string `json:"session_id,omitempty" jsonschema:"Continue this client's command."`
	Stdin      string  `json:"stdin,omitempty" jsonschema:"Text to send before any close."`
	CloseStdin bool    `json:"close_stdin,omitempty" jsonschema:"Deliver pipe EOF. Otherwise stdin stays open for later calls."`
	YieldMS    *int32  `json:"yield_ms,omitempty" jsonschema:"Wait up to this many milliseconds after admission. Default 1000. Zero polls immediately."`
}

// Each SDK session has its own server and command table.
type execTools struct {
	client   pb.SandboxClient
	lifetime context.Context
	slots    chan struct{}
	commands sync.Map // string to *command
}

type command struct {
	stream pb.Sandbox_ExecClient
	cancel context.CancelFunc
	call   sync.Mutex
	closed bool
	done   chan struct{}

	mu             sync.Mutex
	stdout, stderr []byte
	finished       *pb.Finished
	err            error
}

func (t *execTools) call(ctx context.Context, req *mcp.CallToolRequest, a execArgs) (*mcp.CallToolResult, any, error) {
	value, err := t.exec(ctx, req, a)
	return toolResult(value, err)
}

func (t *execTools) exec(ctx context.Context, req *mcp.CallToolRequest, a execArgs) (map[string]any, error) {
	if (a.Script == nil) == (a.SessionID == nil) {
		return nil, errors.New("supply exactly one of script and session_id")
	}
	wait := time.Second
	if a.YieldMS != nil {
		if *a.YieldMS < 0 {
			return nil, errors.New("yield_ms must be nonnegative")
		}
		wait = time.Duration(*a.YieldMS) * time.Millisecond
	}
	var c *command
	var id string
	var rpcCtx context.Context
	if a.Script != nil {
		select {
		case t.slots <- struct{}{}:
		default:
			return nil, errors.New("outstanding command limit (8): collect a final result before starting another command")
		}
		id = rand.Text()
		c = &command{done: make(chan struct{})}
		rpcCtx, c.cancel = context.WithCancel(callContext(t.lifetime, req))
	} else {
		id = *a.SessionID
		value, ok := t.commands.Load(id)
		if !ok {
			return nil, errors.New("unknown command session")
		}
		c = value.(*command)
	}
	if !c.call.TryLock() {
		return nil, errors.New("command already has an active call")
	}
	defer c.call.Unlock()
	stop := context.AfterFunc(ctx, c.cancel)
	defer stop()
	if a.Script != nil {
		if err := c.start(rpcCtx, t.client, *a.Script); err != nil {
			c.cancel()
			<-t.slots
			return nil, err
		}
		t.commands.Store(id, c)
		go c.read()
	} else {
		if _, ok := t.commands.Load(id); !ok {
			return nil, errors.New("unknown command session")
		}
	}
	if c.closed && (a.Stdin != "" || a.CloseStdin) {
		return nil, errors.New("stdin already closed")
	}
	err := c.input(a)
	switch err {
	case io.EOF:
		// Recv supplies the final RPC status after a failed send.
		<-c.done
	case nil:
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			c.cancel()
			<-c.done
		case <-timer.C:
		case <-c.done:
		}
	default:
		c.cancel()
		<-c.done
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	result := map[string]any{}
	for name, data := range map[string][]byte{"stdout": c.stdout, "stderr": c.stderr} {
		part := content(data)
		result[name], result[name+"_encoding"] = part["content"], part["encoding"]
	}
	c.stdout, c.stderr = nil, nil
	if c.finished == nil && c.err == nil {
		result["session_id"] = id
		return result, nil
	}
	t.release(id)
	if c.err != nil {
		result["outcome"] = "unknown"
		if err != nil && err != io.EOF {
			return result, err
		}
		return result, c.err
	}
	result["exit_code"] = c.finished.ExitCode
	result["reason"] = strings.TrimPrefix(c.finished.Reason.String(), "REASON_")
	result["truncated"] = c.finished.Truncated
	return result, nil
}

func (t *execTools) release(id string) {
	if _, ok := t.commands.LoadAndDelete(id); ok {
		<-t.slots
	}
}

func (t *execTools) releaseAll() {
	t.commands.Range(func(id, value any) bool {
		<-value.(*command).done
		t.release(id.(string))
		return true
	})
}

func (c *command) start(ctx context.Context, client pb.SandboxClient, script string) error {
	stream, err := client.Exec(ctx)
	if err != nil {
		return err
	}
	c.stream = stream
	start := &pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{Script: script}}}
	if err := stream.Send(start); err != nil && err != io.EOF {
		return err
	}
	event, err := stream.Recv()
	if err == nil && event.GetAccepted() == nil {
		return errors.New("missing Exec admission")
	}
	return err
}

func (c *command) input(a execArgs) error {
	for data := a.Stdin; len(data) > 0; {
		n := min(len(data), 64<<10)
		if err := c.stream.Send(&pb.ExecInput{Part: &pb.ExecInput_Stdin{Stdin: &pb.Stdin{Data: []byte(data[:n])}}}); err != nil {
			return err
		}
		data = data[n:]
	}
	if a.CloseStdin {
		c.closed = true
		return c.stream.CloseSend()
	}
	return nil
}

func (c *command) read() {
	defer close(c.done)
	defer c.cancel()
	var finished *pb.Finished
	for {
		event, err := c.stream.Recv()
		c.mu.Lock()
		if err != nil {
			if err == io.EOF && finished != nil {
				c.finished = finished
			} else if err == io.EOF {
				c.err = errors.New("Exec stream ended without final status")
			} else {
				c.err = err
			}
			c.mu.Unlock()
			return
		}
		if output := event.GetOutput(); output != nil {
			if output.Source == pb.OutputSource_OUTPUT_SOURCE_STDERR {
				c.stderr = append(c.stderr, output.Data...)
			} else {
				c.stdout = append(c.stdout, output.Data...)
			}
		} else if f := event.GetFinished(); f != nil {
			finished = f
		}
		c.mu.Unlock()
	}
}
