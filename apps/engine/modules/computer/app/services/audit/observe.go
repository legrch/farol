package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// ObserveCommand is one turn of the background work.
type ObserveCommand struct{}

// ObserveResult is what the turn's write answered, empty where it wrote nothing.
type ObserveResult struct{ Recorded string }

// Observe reads at most one process's end and appends it. It runs no command and
// changes no result of the operation that started the process. A read that
// cannot be trusted is not asked for again. Calls do not overlap.
func (s *Service) Observe(ctx context.Context, _ ObserveCommand) (*ObserveResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	reference, due := s.next()
	if !due {
		return &ObserveResult{}, nil
	}
	fact, found := s.Ends.ProcessEnd(ctx, reference)
	if !found {
		return &ObserveResult{}, nil
	}
	settled := fact
	settled.Damaged = false
	if ctx.Err() != nil || !audit.Admissible(reference, settled) {
		s.observed(reference, "")
		return &ObserveResult{}, nil
	}
	result := s.record(reference, fact)
	s.observed(reference, result)
	return &ObserveResult{Recorded: result}, nil
}

func (s *Service) observed(reference audit.Reference, result string) {
	s.Gate.Lock()
	defer s.Gate.Unlock()
	if result == "" {
		s.observer.Lost(reference)
		return
	}
	s.observer.Observed(reference, result)
}
