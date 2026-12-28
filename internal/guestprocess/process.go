// Package guestprocess defines the private pipe records for one Docker exec.
package guestprocess

import "time"

type Launch struct {
	PTY     *Size
	Cmd     string
	Args    []string
	Dir     string
	Env     map[string]string
	Stdin   bool
	Timeout time.Duration
}

type Event struct {
	PTY      []byte `json:",omitempty"`
	Ack      *Ack   `json:",omitempty"`
	PID      int    `json:",omitempty"`
	Failure  bool   `json:",omitempty"`
	Stdout   []byte `json:",omitempty"`
	Stderr   []byte `json:",omitempty"`
	End      *Exit  `json:",omitempty"`
	Released bool   `json:",omitempty"`
}

type Control struct {
	Resize *Size
	Signal int
	Data   []byte
	Close  bool
}

type Size struct {
	Rows, Cols uint16
}

type Ack struct {
	Input  bool
	Closed bool
	Failed bool
}

type Exit struct {
	Code   int
	Exited bool
	Status string
	Error  *string
}
