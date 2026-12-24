// Package guestprocess defines the private pipe records for one Docker exec.
package guestprocess

import "time"

type Launch struct {
	Cmd     string
	Args    []string
	Dir     string
	Env     map[string]string
	Stdin   bool
	Timeout time.Duration
}

type Event struct {
	PID      int    `json:",omitempty"`
	Failure  bool   `json:",omitempty"`
	Stdout   []byte `json:",omitempty"`
	Stderr   []byte `json:",omitempty"`
	End      *Exit  `json:",omitempty"`
	Released bool   `json:",omitempty"`
}

type Exit struct {
	Code   int
	Exited bool
	Status string
	Error  *string
}
