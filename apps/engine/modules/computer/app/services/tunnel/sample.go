package tunnel

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// SampleQuery names the runtime the caller supervises.
type SampleQuery struct{ Runtime string }

// SampleResult is what one probe says of that runtime. Taken is false where no
// sample was taken.
type SampleResult struct {
	Verdict connector.Verdict
	Taken   bool
}

// Sample probes the running transport once and judges it as Check does. No sample
// is taken for a caller that stopped waiting: a probe it cut short says nothing
// about the runtime.
func (s *Service) Sample(ctx context.Context, query SampleQuery) (*SampleResult, error) {
	if ctx.Err() != nil {
		return &SampleResult{}, nil
	}
	owner := s.held()
	ready := owner != nil && owner.Ready(ctx)
	if ctx.Err() != nil {
		return &SampleResult{}, nil
	}
	_, verdict := sampled(s.snapshot(), query.Runtime, ready)
	return &SampleResult{Verdict: verdict, Taken: true}, nil
}
