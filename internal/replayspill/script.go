// Package replayspill shares fixed Harbor spill scripts with timing validation.
package replayspill

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
)

type Phase string

const (
	Prepare Phase = "prepare"
	Capture Phase = "capture"
	Publish Phase = "publish"
	Cleanup Phase = "cleanup"
)

//go:embed replay_spill.sh
var harborStdoutSpillScript string

func Script(phase Phase) string {
	return "action=" + string(phase) + "\n" + harborStdoutSpillScript
}

func Fingerprint(phase Phase) string {
	sum := sha256.Sum256([]byte(Script(phase)))
	return hex.EncodeToString(sum[:])
}
