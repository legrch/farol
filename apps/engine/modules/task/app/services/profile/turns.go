package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

// TurnsQuery, TurnsResult and RetainedSelection serve Turns, which no
// production code calls; tests, composition's included, are the only readers.
type TurnsQuery struct{}

type TurnsResult struct{ Turns map[string]RetainedSelection }

// RetainedSelection is what one issued address was selected over.
type RetainedSelection struct {
	Turn  capability.ProfileTurn
	Route repo.SelectedJournal
}

// Turns is observation only; it neither selects nor advances, and it leaves out
// provisional addresses. No production code calls it; tests, composition's
// included, are the only readers.
func (s *Selector) Turns(_ context.Context, _ TurnsQuery) (*TurnsResult, error) {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	out := make(map[string]RetainedSelection, len(s.turns))
	for id, record := range s.turns {
		if record.provisional {
			continue
		}
		out[id] = RetainedSelection{Turn: record.turn, Route: record.route}
	}
	return &TurnsResult{Turns: out}, nil
}
