package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// WithholdCommand is what the engine before this one left open.
type WithholdCommand struct {
	// Changes are the owner's changes it gave no answer to, or withheld.
	Changes []settings.Change
	// Unknown says that it withheld a change which nobody can name.
	Unknown bool
}

// WithholdResult is its answer.
type WithholdResult struct{}

// Withhold compares them with the saved document. A change that takes nothing
// away from it was saved, or never took anything: nothing is held for it. Any
// other is held, here and in the mark, until it is made again or the owner keeps
// what is saved. The settings are not written and nothing is repeated here.
func (s *Service) Withhold(ctx context.Context, command WithholdCommand) (*WithholdResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	var saved *document.Object
	if s.readable() {
		saved = s.current()
	}
	if command.Unknown || saved == nil && len(command.Changes) > 0 {
		s.withhold(true)
	}
	if saved != nil {
		before := s.floored(saved)
		for _, change := range command.Changes {
			s.inherit(asOwner(ctx), before, change)
		}
	}
	s.record()
	s.judge()
	return &WithholdResult{}, nil
}

// withhold holds everything until the owner keeps what is saved: nobody can say
// what is to be held. The mark says so too where the owner's own change is not
// known. The caller holds the turn.
func (s *Service) withhold(marked bool) {
	s.asked = s.asked.With(settings.Reduction{}, marked)
	s.holdBack()
}
