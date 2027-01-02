package guide

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
)

type ObserveGuideCommand struct {
	OperationID string
}
type ObserveGuideResult struct {
	access.Answer
}

// ObserveGuide never starts work. A live connection or an owner's Stop retires
// the notice permanently, even if the connector later disappears.
func (s *Service) ObserveGuide(ctx context.Context, cmd ObserveGuideCommand) (*ObserveGuideResult, error) {
	s.mu.Lock()
	r := s.results[cmd.OperationID]
	if r == nil {
		s.mu.Unlock()
		return &ObserveGuideResult{access.Answer{
			OperationID: cmd.OperationID,
			State:       "unknown",
		}}, nil
	}
	a := r.answer
	s.mu.Unlock()
	if a.LeftStopped && (s.deps.Connection.OwnerStops() != r.stops || access.Live(s.deps.Settings.Current(ctx))) {
		s.mu.Lock()
		r.answer.LeftStopped = false
		a = r.answer
		s.mu.Unlock()
	}
	return &ObserveGuideResult{a}, nil
}
