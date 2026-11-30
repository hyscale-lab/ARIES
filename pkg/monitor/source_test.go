package monitor

import (
	"context"
	"errors"
	"testing"

	"github.com/hyscale-lab/aries/pkg/core"
)

type partSource struct {
	readings []core.ResourceReading
	err      error
	grace    int
	closed   bool
}

func (p *partSource) Sample(context.Context) ([]core.ResourceReading, error) {
	return p.readings, p.err
}
func (p *partSource) Close() error { p.closed = true; return p.err }

type tolerantPart struct{ *partSource }

func (p tolerantPart) BaselineGracePeriod() int { return p.grace }

func TestCombineJoinsReadingsAndKeepsTheLongestGrace(t *testing.T) {
	harness := &partSource{readings: []core.ResourceReading{{RuntimeID: "harness"}}, grace: 30}
	sandbox := &partSource{readings: []core.ResourceReading{{RuntimeID: "sandbox"}}, grace: 4}
	source := Combine(tolerantPart{harness}, tolerantPart{sandbox})
	readings, err := source.Sample(context.Background())
	if err != nil || len(readings) != 2 || readings[0].RuntimeID != "harness" || readings[1].RuntimeID != "sandbox" {
		t.Fatalf("Sample = %+v, %v", readings, err)
	}
	if grace := source.(BaselineTolerantSource).BaselineGracePeriod(); grace != 30 {
		t.Fatalf("grace = %d", grace)
	}
	sandbox.err = errors.New("exporter down")
	if _, err := source.Sample(context.Background()); err == nil {
		t.Fatal("a failing part did not fail the sample")
	}
	if err := source.Close(); err == nil || !harness.closed || !sandbox.closed {
		t.Fatalf("Close = %v, closed %v %v", err, harness.closed, sandbox.closed)
	}
	if single := Combine(harness); single != ResourceSource(harness) {
		t.Fatal("one source was wrapped")
	}
}
