package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/hyscale-lab/aries/pkg/replay"
)

const ledgerDigest = "6bcd30cde19400910111b50bb3494c4ef4a186b1fe64c0f5f6d28b326caed26b"

type groupRow struct {
	Group     int             `json:"group"`
	Tool      string          `json:"tool_id_sha256"`
	Sequences []int           `json:"source_sequences"`
	Progress  string          `json:"progress"`
	Handles   string          `json:"outstanding_background_handles"`
	Decision  boundaryReceipt `json:"decision"`
	At        int64           `json:"decision_unix_ns"`
}

type campaign struct {
	Groups    []groupRow `json:"groups"`
	Ungrouped []int      `json:"ungrouped"`
	s         *session
	groupOf   [18]int
	receipts  [18]string
	from      [18]string
	ledger    []byte
}

func loadCampaign(path, arm string, plan replay.Plan, l *lifecycle) (*campaign, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != ledgerDigest {
		return nil, errors.New("unqualified boundary ledger")
	}
	var c campaign
	if err = json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	c.ledger = data
	for i := range c.Groups {
		g := &c.Groups[i]
		if g.Progress != "unknown" || g.Handles != "unproven" {
			return nil, errors.New("progress contract differs")
		}
		g.Decision = boundaryReceipt{Step: g.Group, Action: "not-completed"}
		for _, n := range g.Sequences {
			c.groupOf[n] = g.Group
		}
	}
	for _, call := range plan.Calls {
		n := int(call.Sequence)
		if n < 1 || n > 17 {
			return nil, errors.New("unexpected sequence")
		}
		i := c.groupOf[n]
		if i == 0 && call.ToolCallID != "" || i != 0 && fmt.Sprintf("%x", sha256.Sum256([]byte(call.ToolCallID))) != c.Groups[i-1].Tool {
			return nil, errors.New("tool identity differs")
		}
	}
	c.s = &session{latest: base, branch: l.dir, caller: "envd-root", live: true, dirty: true, stock: arm == "stock", restore: l.restore, publish: l.publish}
	return &c, nil
}

// The caller holds the observer lock. Each live dispatch invalidates before RPC admission.
func (c *campaign) admit(ctx context.Context, n int) error {
	id, _, err := c.s.begin(ctx, "", nil) // No qualified immutable file view for this occurrence.
	c.from[n] = id
	return err
}
func (c *campaign) receipt(ctx context.Context, n int, hash string) {
	c.receipts[n] = hash
	if c.from[n] == "" {
		return
	}
	c.s.end()
	i := c.groupOf[n]
	if i == 0 {
		return
	}
	g := &c.Groups[i-1]
	for _, seq := range g.Sequences {
		if c.receipts[seq] == "" {
			return
		}
	}
	// This pinned ledger has no pause authorization, even when every RPC returned.
	g.Decision, _ = c.s.boundary(ctx, g.Group, false)
	g.At = time.Now().UnixNano()
}
