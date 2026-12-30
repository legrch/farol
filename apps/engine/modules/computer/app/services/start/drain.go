package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// DrainCommand stops the running connector for work of Farol's own. The caller
// holds the reservation and the slot, as for a Start with Held.
type DrainCommand struct{}

// DrainResult is its answer: done only where the stop is confirmed.
type DrainResult struct{ Outcome }

// Drain halts the connector as every stop does and records nothing of the
// runtime. A refused one leaves no row of the operations log. The holds are its
// admission: it is not registered as what is under way, so that an attempt which
// has not taken them yet, and will be refused there, does not turn the drain into
// one that was never tried. Once begun it runs to its end.
func (s *Service) Drain(ctx context.Context, _ DrainCommand) (*DrainResult, error) {
	kept := context.WithoutCancel(ctx)
	// An original stop that is pending is not crossed.
	if !s.deps.Slot.Claimed() || !s.deps.Reservation.Stands(kept) || !s.stopClear(kept) {
		return &DrainResult{s.refused(kept, connector.RefusedAuthority)}, nil
	}
	switch _, end := s.turned(kept, order{ended: connector.EndedByChange, source: capability.LogOwner, own: true}, new(connector.StartRevision)); end {
	case haltConfirmed:
		return &DrainResult{s.answer(kept, connector.RecordDone, "")}, nil
	// The look which counts is the halt's own: what it did not begin is refused.
	case haltUntouched:
		return &DrainResult{s.refused(kept, connector.RefusedAuthority)}, nil
	case haltHeld:
		return &DrainResult{s.answer(kept, Unknown, string(end.unconfirmed()))}, nil
	}
	return &DrainResult{s.answer(kept, Unknown, string(connector.RefusedStopUnconfirmed))}, nil
}
