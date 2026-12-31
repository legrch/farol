package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// How long after a volume took no write as large as a publication, or a Stop
// restricted, it is asked again.
const roomRetry = 30 * time.Second

// judge shows whether the document is withheld, which a write and a publication
// may have changed. What cannot be read is, where anything was refused. The
// caller holds the turn.
func (s *Capability) judge() {
	current := s.current()
	withheld := !s.asked.None() && (current == nil || !s.asked.Covered(s.floored(current)))
	var stays *settings.AccessStays
	if withheld && current != nil {
		stays = s.asked.Stays(s.floored(current))
	}
	s.mu.lock()
	defer s.mu.unlock()
	if s.withheld != withheld || !s.stays.Same(stays) {
		s.stays = stays
		s.withheld = withheld
		s.mark()
	}
}

// judged is an outcome with the state after judge.
func (s *Capability) judged(outcome Outcome) Outcome {
	s.judge()
	s.mu.lock()
	defer s.mu.unlock()
	outcome.Sequence, outcome.Withheld, outcome.Served, outcome.Stays = s.sequence, s.withheld, s.served, s.stays
	return outcome
}

// inherit holds one change of the engine before this one where it still takes
// something away from the saved document. The caller holds the turn.
func (s *Capability) inherit(ctx context.Context, before *document.Object, change settings.Change) {
	candidate, takes, unknown := settings.Inherited(before, change)
	switch {
	case unknown:
		s.withhold(true)
	case takes:
		s.reduce(ctx, before, candidate)
		s.holdBack()
	}
}

// asOwner marks the context of a change the owner makes. What it takes away is
// marked on disk until it is known as saved.
func asOwner(ctx context.Context) context.Context {
	return context.WithValue(ctx, capability.ByOwner{}, true)
}

func byOwner(ctx context.Context) bool {
	return ctx.Value(capability.ByOwner{}) != nil
}

// confirms reports a write of the owner while an approval is unpublished: it
// publishes also where it changes nothing served.
func (s *Capability) confirms(ctx context.Context) bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.owed && byOwner(ctx)
}

// due is owes for a caller that holds mu.
func (s *Capability) due() bool {
	return s.owed && !s.heldBack && !s.fenced && !s.quiet && !s.stopped && (s.retry.IsZero() || !s.deps.Now().Before(s.retry))
}
