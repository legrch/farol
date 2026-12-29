package publication

import "context"

// WithCurrentQuery runs Inspect over the current root state.
type WithCurrentQuery struct {
	Inspect func(Current) error
}

// WithCurrentResult reports an accepted inspection.
type WithCurrentResult struct{}

// WithCurrent holds F, then R, across Inspect, so a withdrawal, a poison and
// a republication wait for the check. Inspect performs no IO, takes no root
// gate and returns its own refusal, which WithCurrent returns unchanged.
func (s *Service) WithCurrent(_ context.Context, q WithCurrentQuery) (*WithCurrentResult, error) {
	if q.Inspect == nil {
		return nil, s.unavailable()
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	if err := q.Inspect(Current{Revision: s.activation.Revision, Active: s.activation.Active, Exhausted: s.activation.Exhausted, Withdrawing: s.activation.Withdrawing, Unknown: s.unknown, Known: s.knownCopy()}); err != nil {
		return nil, err
	}
	return &WithCurrentResult{}, nil
}
