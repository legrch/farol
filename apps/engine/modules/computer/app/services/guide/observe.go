package guide

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
)

type ObserveCommand struct {
	OperationID string
}
type ObserveResult struct {
	access.Answer
}

// Observe never starts work. A live connection or an owner's Stop retires
// the notice permanently, even if the connector later disappears.
func (s *Service) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	s.mu.Lock()
	r := s.results[cmd.OperationID]
	if r == nil {
		s.mu.Unlock()
		return &ObserveResult{access.Answer{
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
	return &ObserveResult{a}, nil
}
