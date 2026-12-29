package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// MissCommand says that a command of the owner is refused before its change
// reaches the settings.
type MissCommand struct{}

// MissResult is its answer.
type MissResult struct{}

// Miss counts it as Change would: only over a lost writer.
func (s *Service) Miss(ctx context.Context, _ MissCommand) (*MissResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	if s.lost() {
		s.missed(ctx, nil, Outcome{})
	}
	return &MissResult{}, nil
}

// missed is the answer to a change that a lost writer refused. The writer holds
// no document any more, so while it lives one of the owner counts as taking
// something away, whatever it is; the mark names it by the file. The caller holds
// the turn, and asked before the change ran whether it was lost.
func (s *Service) missed(ctx context.Context, change settings.Change, outcome Outcome) Outcome {
	if byOwner(ctx) {
		s.withhold(false)
		if change != nil {
			s.miss(ctx, change)
		}
		s.finish()
		// The loss itself withdrew nothing where a Stop was being recorded.
		_ = s.fence(ctx)
		if outcome.Status != Done && s.heldAlone() {
			outcome.Code = heldHere[outcome.Status]
		}
	}
	return s.judged(outcome)
}
