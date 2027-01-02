package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Drain halts the running connector for work of Farol's own, as every stop does,
// and records nothing of the runtime. It is done only where the stop is
// confirmed. The caller holds the reservation and the slot, as for a start with
// Held. A refused one leaves no row of the operations log. The holds are its
// admission: it is not registered as what is under way, so that an attempt which
// has not taken them yet, and will be refused there, does not turn the drain into
// one that was never tried. Once begun it runs to its end.
func (s *Capability) Drain(ctx context.Context) capabilityport.ConnectionAnswer {
	kept := context.WithoutCancel(ctx)
	// An original stop that is pending is not crossed.
	if !s.deps.Slot.Claimed() || !s.deps.Reservation.Stands(kept) || !s.stopClear(kept) {
		return refused(domain.ErrConnectorAuthority)
	}
	switch _, end := s.turned(kept, order{
		ended:  connector.EndedByChange,
		source: logOwner,
		own:    true,
	}, new(connector.StartRevision)); end {
	case haltConfirmed:
		return answer(connector.RecordDone, "")
	// The look which counts is the halt's own: what it did not begin is refused.
	case haltUntouched:
		return refused(domain.ErrConnectorAuthority)
	case haltHeld:
		return answer(connector.RecordUnknown, string(end.unconfirmed()))
	}
	return answer(connector.RecordUnknown, string(domain.ErrConnectorStopUnconfirmed))
}
