// Package grpcexec runs foreground commands through the streaming test client.
package grpcexec

import (
	"context"
	"errors"
	"io"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
)

type Result struct {
	*pb.Finished
	Stdout, Stderr []byte
}

func Run(ctx context.Context, client pb.SandboxClient, start *pb.Start) (Result, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var r Result
	stream, err := client.Exec(ctx)
	if err != nil {
		return r, err
	}
	if err = stream.Send(&pb.ExecInput{Part: &pb.ExecInput_Start{Start: start}}); err != nil && err != io.EOF {
		return r, err
	}
	if err = stream.CloseSend(); err != nil {
		return r, err
	}
	event, err := stream.Recv()
	if err != nil {
		return r, err
	}
	if event.GetAccepted() == nil {
		return r, errors.New("missing Accepted")
	}
	for {
		event, err = stream.Recv()
		if err == io.EOF && r.Finished != nil {
			return r, nil
		}
		if err != nil {
			return r, err
		}
		if r.Finished != nil {
			return r, errors.New("event after Finished")
		}
		if r.Finished = event.GetFinished(); r.Finished != nil {
			continue
		}
		out := event.GetOutput()
		switch out.GetSource() {
		case pb.OutputSource_OUTPUT_SOURCE_STDOUT:
			r.Stdout = append(r.Stdout, out.Data...)
		case pb.OutputSource_OUTPUT_SOURCE_STDERR:
			r.Stderr = append(r.Stderr, out.Data...)
		default:
			return r, errors.New("unexpected foreground event")
		}
	}
}
