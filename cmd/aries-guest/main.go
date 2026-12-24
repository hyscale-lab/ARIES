// aries-guest serves one command over a Docker exec attachment.
package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/hyscale-lab/aries/internal/guestfs"
	"github.com/hyscale-lab/aries/internal/guestprocess"
	"golang.org/x/sys/unix"
)

func main() {
	const commandArgs = 2
	if len(os.Args) != commandArgs {
		os.Exit(1)
	}
	switch os.Args[1] {
	case "filesystem":
		if err := guestfs.Run(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		return
	case "process":
	default:
		os.Exit(1)
	}
	var launch guestprocess.Launch
	if err := json.NewDecoder(os.Stdin).Decode(&launch); err != nil {
		os.Exit(1)
	}
	out := &events{encoder: json.NewEncoder(os.Stdout)}
	if err := run(launch, out); err != nil {
		out.send(guestprocess.Event{Failure: true})
	}
}

type events struct {
	mu      sync.Mutex
	encoder *json.Encoder
}

func (out *events) send(event guestprocess.Event) {
	out.mu.Lock()
	defer out.mu.Unlock()
	if out.encoder != nil {
		if err := out.encoder.Encode(event); err != nil || event.Released {
			out.encoder = nil
		}
	}
}

type output struct {
	events *events
	stderr bool
}

func (w output) Write(p []byte) (int, error) {
	if w.stderr {
		w.events.send(guestprocess.Event{Stderr: p})
	} else {
		w.events.send(guestprocess.Event{Stdout: p})
	}
	return len(p), nil
}

// The direct child has exited when the read deadline interrupts the copy.
// Only this reader consumes the remaining bytes, even if a descendant writes more.
func (w output) forward(r *os.File) error {
	_, err := io.Copy(w, r)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		return err
	}
	if err := r.SetReadDeadline(time.Time{}); err != nil {
		return err
	}
	pending, err := unix.IoctlGetInt(int(r.Fd()), unix.TIOCINQ)
	if err != nil {
		return err
	}
	_, err = io.CopyN(w, r, int64(pending))
	return err
}

func run(launch guestprocess.Launch, out *events) error {
	for key, value := range launch.Env {
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	cmd := exec.Command(launch.Cmd, launch.Args...)
	cmd.Dir = launch.Dir
	if _, explicit := launch.Env["PWD"]; explicit {
		// With a nil environment, os/exec replaces PWD with cmd.Dir.
		cmd.Env = os.Environ()
	}
	stdout, writeOut, err := os.Pipe()
	if err != nil {
		return err
	}
	defer stdout.Close()
	defer writeOut.Close()
	stderr, writeErr, err := os.Pipe()
	if err != nil {
		return err
	}
	defer stderr.Close()
	defer writeErr.Close()
	cmd.Stdout, cmd.Stderr = writeOut, writeErr
	var stdin io.WriteCloser
	if launch.Stdin {
		var err error
		stdin, err = cmd.StdinPipe()
		if err != nil {
			return err
		}
	}
	// Hold both pipe readers until the child has passed exec.
	if err := cmd.Start(); err != nil {
		return err
	}
	writeOut.Close()
	writeErr.Close()
	signal.Ignore(syscall.SIGPIPE)
	out.send(guestprocess.Event{PID: cmd.Process.Pid})
	var drains sync.WaitGroup
	defer drains.Wait()
	outputs := []*os.File{stdout, stderr}
	forwarded := make(chan error, len(outputs))
	for _, r := range outputs {
		drains.Go(func() {
			forwarded <- (output{events: out, stderr: r == stderr}).forward(r)
			// A descendant may keep writing after the terminal event.
			_, _ = io.Copy(io.Discard, r)
		})
	}

	var deadline <-chan time.Time
	if launch.Timeout > 0 {
		timer := time.NewTimer(launch.Timeout)
		defer timer.Stop()
		deadline = timer.C
	}
	lost := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(lost)
	}()
	done := make(chan error, 1)
	go func() {
		waitErr := cmd.Wait()
		for _, r := range outputs {
			_ = r.SetReadDeadline(time.Now())
		}
		for range outputs {
			if err := <-forwarded; err != nil {
				waitErr = err
			}
		}
		done <- waitErr
	}()
	for {
		select {
		case <-deadline:
			_ = cmd.Process.Kill()
		case err = <-done:
			end := &guestprocess.Exit{Exited: cmd.ProcessState.Exited(), Code: cmd.ProcessState.ExitCode(), Status: cmd.ProcessState.String()}
			if err != nil {
				message := err.Error()
				end.Error = &message
			}
			out.send(guestprocess.Event{End: end})
			return nil
		case <-lost:
			if stdin != nil {
				if err := stdin.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
					return err
				}
			}
			out.send(guestprocess.Event{Released: true})
			<-done
			return nil
		}
	}
}
