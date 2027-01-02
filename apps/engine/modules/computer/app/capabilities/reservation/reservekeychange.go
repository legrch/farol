package reservation

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ReserveKeyChange takes the reservation and the connector's slot for a change of the
// connector key. An unfinished original stop refuses it, and so does a desktop
// that quits.
func (s *Capability) ReserveKeyChange(ctx context.Context) (func(), connector.Recorded) {
	if s == nil {
		return nil, connector.Recorded{
			Status: connector.RecordRefused,
			Code:   codeTransition,
		}
	}
	ctx = context.WithoutCancel(ctx)
	release, _ := s.try(capabilityport.HolderChange, admission.Configure)
	if release == nil {
		return nil, s.refused(ctx, codeTransition)
	}
	// Until the reservation is granted, every way out gives it back, a panic of
	// a port included.
	granted := false
	defer func() {
		if !granted {
			release()
		}
	}()
	if s.deps.Desktop.Facts().Closed {
		return nil, s.refused(ctx, codeTransition)
	}
	free, claimed := s.deps.Slot.Claim()
	if !claimed {
		return nil, s.refused(ctx, codeRunning)
	}
	defer func() {
		if !granted {
			free()
		}
	}()
	switch ledger, err := s.deps.Stops.Status(ctx); {
	case ledger.Pending():
		// The reservation is held here, so no change is under way that would
		// finish it. Also where the journal cannot be read, by what it last knew.
		return nil, s.refused(ctx, codeStopUnfinished)
	case err != nil:
		return nil, s.refused(ctx, codeTransition)
	}
	both := func() {
		defer release()
		free()
	}
	reserved := s.answer(ctx, connector.RecordDone, "")
	granted = true
	return both, reserved
}
