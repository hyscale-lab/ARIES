// Package testutil provides fixtures for contract tests.
package testutil

import "io"

// FinalReadError returns an error with the last bytes, then EOF.
type FinalReadError struct {
	Data []byte
	Err  error
}

func (r *FinalReadError) Read(p []byte) (int, error) {
	if len(r.Data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.Data)
	r.Data = r.Data[n:]
	if len(r.Data) == 0 {
		return n, r.Err
	}
	return n, nil
}
