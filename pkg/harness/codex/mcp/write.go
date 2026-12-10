package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"io"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
)

type writeArgs struct {
	pathArgs
	Content  string `json:"content" jsonschema:"Complete replacement content, including any final newline."`
	Encoding string `json:"encoding,omitempty" jsonschema:"Use text (default) or base64."`
}

func (f fileTools) writeFile(ctx context.Context, args writeArgs) (map[string]any, error) {
	var data []byte
	switch args.Encoding {
	case "", "text":
		data = []byte(args.Content)
	case "base64":
		var err error
		data, err = base64.StdEncoding.Strict().DecodeString(args.Content)
		if err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("encoding must be text or base64")
	}
	size := int64(len(data))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := f.client.WriteFile(ctx)
	if err != nil {
		return nil, err
	}
	err = stream.Send(&pb.WriteFileRequest{Part: &pb.WriteFileRequest_Header{Header: &pb.WriteFileHeader{Path: args.Path, Size: size}}})
	for len(data) > 0 && err == nil {
		n := min(len(data), 64<<10)
		err = stream.Send(&pb.WriteFileRequest{Part: &pb.WriteFileRequest_Chunk{Chunk: data[:n]}})
		data = data[n:]
	}
	// A send can return EOF before the client receives the server's status.
	if err != nil && err != io.EOF {
		return nil, err
	}
	reply, err := stream.CloseAndRecv()
	if err != nil {
		return nil, err
	}
	if reply.BytesWritten != size {
		return nil, errors.New("WriteFile returned an incorrect byte count")
	}
	return map[string]any{"bytes_written": reply.BytesWritten, "created": reply.Created}, nil
}
