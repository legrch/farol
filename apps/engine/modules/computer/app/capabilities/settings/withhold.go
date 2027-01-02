package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Withhold takes what the engine before this one left open: changes are the
// owner's changes it gave no answer to, or withheld, and unknown says that it
// withheld a change which nobody can name.
//
// It compares them with the saved document. A change that takes nothing
// away from it was saved, or never took anything: nothing is held for it. Any
// other is held, here and in the mark, until it is made again or the owner keeps
// what is saved. The settings are not written and nothing is repeated here.
func (s *Capability) Withhold(ctx context.Context, changes []settings.Change, unknown bool) {
	defer s.enter(context.WithoutCancel(ctx))()
	var saved *document.Object
	if s.readable(ctx) {
		saved = s.current()
	}
	if unknown || saved == nil && len(changes) > 0 {
		s.withhold(true)
	}
	if saved != nil {
		before := s.floored(saved)
		for _, change := range changes {
			s.inherit(asOwner(ctx), before, change)
		}
	}
	s.record()
	s.judge()
}

// withhold holds everything until the owner keeps what is saved: nobody can say
// what is to be held. The mark says so too where the owner's own change is not
// known. The caller holds the turn.
func (s *Capability) withhold(marked bool) {
	s.asked = s.asked.With(reduction.Reduction{}, marked)
	s.holdBack()
}
