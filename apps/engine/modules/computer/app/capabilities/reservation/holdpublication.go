package reservation

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// HoldPublication takes the reservation for the current approval.
// A connector's core serves only
// the publication it began with, so while one starts or runs the publication is
// refused, before anything is withdrawn. Neither a closed desktop nor an
// unfinished original stop is asked about: a new host publishes before the
// desktop said what it knows, and the settings owner answers for the stop.
func (s *Capability) HoldPublication(ctx context.Context) (func(), string) {
	if s == nil {
		return nil, codeTransition
	}
	ctx = context.WithoutCancel(ctx)
	release, held := s.try(capabilityport.HolderChange, "")
	// Until the reservation is granted, every way out gives it back, a panic of
	// a port included.
	granted := false
	defer func() {
		if release != nil && !granted {
			release()
		}
	}()
	switch state := s.deps.Starts.State(); {
	// Asked under the reservation, where no start can begin any more. A start that
	// saves a key first runs under the reservation of that change.
	case held.HeldBy == capabilityport.HolderStart || state.Starting || state.Running:
		return nil, s.refused(ctx, admission.ConnectorStop).Code
	case release == nil:
		return nil, s.refused(ctx, codeTransition).Code
	}
	answer := s.answer(ctx, connector.RecordDone, "")
	granted = true
	return release, answer.Code
}
