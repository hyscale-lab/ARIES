package monitor

import (
	"context"
	"errors"

	"github.com/hyscale-lab/aries/pkg/core"
)

// ErrUnsupported marks a capability absent for the entire source. Return it from
// the initial Sample call, optionally wrapped with a deployment-specific reason.
// Ordinary discovery, permission, and transient failures must not use this value.
var ErrUnsupported = errors.New("resource measurements unsupported")

// ResourceSource is implemented by each deployment package that can observe
// runtime resources. It returns raw counters and gauges so monitor can produce
// one portable rate and artifact schema.
type ResourceSource interface {
	Sample(context.Context) ([]core.ResourceReading, error)
	Close() error
}

// Combine reads several sources as one, for a run whose runtimes live on more
// than one backend, such as a Kubernetes harness with Cube sandboxes. A
// sample fails when any part fails. The baseline grace period is the longest
// any part declares.
func Combine(sources ...ResourceSource) ResourceSource {
	if len(sources) == 1 {
		return sources[0]
	}
	return combined(sources)
}

type combined []ResourceSource

func (sources combined) Sample(ctx context.Context) ([]core.ResourceReading, error) {
	var readings []core.ResourceReading
	for _, source := range sources {
		part, err := source.Sample(ctx)
		if err != nil {
			return nil, err
		}
		readings = append(readings, part...)
	}
	return readings, nil
}

func (sources combined) Close() error {
	var errs []error
	for _, source := range sources {
		errs = append(errs, source.Close())
	}
	return errors.Join(errs...)
}

func (sources combined) BaselineGracePeriod() int {
	longest := 0
	for _, source := range sources {
		if tolerant, ok := source.(BaselineTolerantSource); ok {
			longest = max(longest, tolerant.BaselineGracePeriod())
		}
	}
	return longest
}
