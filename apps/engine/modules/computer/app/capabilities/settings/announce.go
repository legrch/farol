package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Announce raises the mark for a change that takes something away, before
// anything is stopped for it: whatever ends Farol from there on leaves the mark
// or the saved change. The change itself follows it, or unmade, which is
// Retract: refused says that the answer to the change is a refusal.
func (s *Capability) Announce(ctx context.Context, change request.Change) (unmade func(refused bool) (code string)) {
	decided := change.Decided()
	defer s.enter(context.WithoutCancel(ctx))()
	switch {
	case !byOwner(ctx) || decided == nil:
	case change.Generation != nil && (!s.readable(ctx) || !change.Pinned(s.current())):
		// A stale guide step has no reduction to mark.
	case s.lost():
		s.miss(ctx, decided)
		s.record()
		s.judge()
	default:
		// Over a file that cannot be read, the last document known is compared.
		s.readable(ctx)
		if s.announced = s.lowers(decided); s.announced != nil {
			s.record()
		}
	}
	// What cannot be marked is said by the change, or by what takes it back.
	return func(refused bool) string {
		return s.Retract(ctx, !refused)
	}
}

// lowers is what the owner's change is to take away from the last document
// known, nil where that is nothing of what he chose.
func (s *Capability) lowers(change settings.Change) *reduction.Reduction {
	current := s.current()
	if current == nil {
		return nil
	}
	before := s.floored(current)
	s.mu.Lock()
	floor := s.floor
	s.mu.Unlock()
	return reduction.Lowers(before, change, floor)
}

// unheard refuses a change over a file that a write left unread. What the owner
// was to take away with it is held.
func (s *Capability) unheard(ctx context.Context, change settings.Change) Outcome {
	code := codeReadFailed
	if byOwner(ctx) && change != nil {
		if taken := s.lowers(change); taken != nil {
			s.announced = nil
			s.retain(ctx, *taken)
			if s.unkept(taken) {
				code = heldHere[Refused]
			}
		}
	}
	return s.refused(code)
}
