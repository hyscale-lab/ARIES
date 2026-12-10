package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"unicode/utf8"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
)

type readFileArgs struct {
	pathArgs
	MaxBytes int64 `json:"max_bytes,omitempty" jsonschema:"Maximum bytes to return. Zero reads to EOF."`
}

type readLinesArgs struct {
	pathArgs
	FirstLine    int64 `json:"first_line" jsonschema:"First line to return (one-based)."`
	MaxLines     int64 `json:"max_lines" jsonschema:"Maximum number of lines to return."`
	MaxLineBytes int64 `json:"max_line_bytes,omitempty" jsonschema:"Maximum bytes per line before its newline. Zero keeps each complete line."`
}

func content(data []byte) map[string]any {
	if utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
		return map[string]any{"content": string(data), "encoding": "text"}
	}
	return map[string]any{"content": base64.StdEncoding.EncodeToString(data), "encoding": "base64"}
}

func (f fileTools) readFile(ctx context.Context, args readFileArgs) (map[string]any, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := f.client.ReadFile(ctx, &pb.ReadFileRequest{Path: args.Path, MaxBytes: args.MaxBytes})
	if err != nil {
		return nil, err
	}
	first, err := stream.Recv()
	if err != nil {
		return nil, err
	}
	header := first.GetHeader()
	if header == nil {
		return nil, errors.New("missing ReadFile header")
	}
	var data bytes.Buffer
	for {
		frame, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		chunk, ok := frame.Part.(*pb.ReadFileResponse_Chunk)
		if !ok {
			return nil, errors.New("unexpected ReadFile frame")
		}
		data.Write(chunk.Chunk)
	}
	result := content(data.Bytes())
	result["size"], result["truncated"] = header.Size, header.Truncated
	return result, nil
}

func (f fileTools) readLines(ctx context.Context, args readLinesArgs) (map[string]any, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := f.client.ReadLines(ctx, &pb.ReadLinesRequest{Path: args.Path, FirstLine: args.FirstLine, MaxLines: args.MaxLines, MaxLineBytes: args.MaxLineBytes})
	if err != nil {
		return nil, err
	}
	var data bytes.Buffer
	var summary *pb.ReadLinesSummary
	for {
		frame, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if summary != nil {
			return nil, errors.New("unexpected frame after ReadLines summary")
		}
		switch part := frame.Part.(type) {
		case *pb.ReadLinesResponse_Chunk:
			data.Write(part.Chunk)
		case *pb.ReadLinesResponse_Summary:
			summary = part.Summary
		default:
			return nil, errors.New("unexpected ReadLines frame")
		}
	}
	if summary == nil {
		return nil, errors.New("missing ReadLines summary")
	}
	result := content(data.Bytes())
	result["size"], result["total_lines"] = summary.Size, summary.TotalLines
	result["ends_with_newline"], result["more"] = summary.EndsWithNewline, summary.More
	return result, nil
}
