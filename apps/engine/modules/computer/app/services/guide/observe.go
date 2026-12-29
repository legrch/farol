package guide

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

type ObserveQuery struct{ OperationID string }
type ObserveResult struct{ access.Answer }

// Observe never starts work. A live connection or an owner's Stop retires
// the notice permanently, even if the connector later disappears.
func (s *Service) Observe(ctx context.Context, q ObserveQuery) (*ObserveResult, error) {
	s.lock()
	r := s.results[q.OperationID]
	if r == nil {
		s.unlock()
		return &ObserveResult{access.Answer{OperationID: q.OperationID, State: "unknown"}}, nil
	}
	a := r.answer
	s.unlock()
	if a.LeftStopped && (s.deps.Connection.OwnerStops() != r.stops || access.Live(s.deps.Settings.GuideDocument(ctx))) {
		s.lock()
		r.answer.LeftStopped = false
		a = r.answer
		s.unlock()
	}
	return &ObserveResult{a}, nil
}
