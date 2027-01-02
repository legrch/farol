package start

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Halt stops the running connector for a change of authority. Parent identifies
// the original stop whose admission must run under the halt lock. The caller
// holds the reservation and the slot. An ordinary halt has no admission. An
// error is a stop that is not confirmed. Once begun it runs to its end.
func (s *Capability) Halt(ctx context.Context, asked capabilityport.OriginalHalt) (capabilityport.Halted, error) {
	kept := context.WithoutCancel(ctx)
	if (asked.Parent == "") != (asked.Admit == nil) || !s.deps.Slot.Claimed() || !s.deps.Reservation.Stands(kept) {
		return capabilityport.Halted{}, errStopUnconfirmed
	}
	s.turn.Lock()
	defer s.turn.Unlock()
	// Revision is that of the Stop this halt began, which the confirmation it
	// asks for must carry.
	var revision connector.StartRevision
	closed, end := s.ordered(kept, order{
		ended:  connector.EndedByChange,
		parent: asked.Parent,
		admit:  asked.Admit,
	}, &revision)
	if end != haltConfirmed {
		return capabilityport.Halted{}, errStopUnconfirmed
	}
	return capabilityport.Halted{
		Revision: revision,
		Closure: capabilityport.Closure{
			Closed:            closed.Closed,
			OperationID:       closed.OperationID,
			Digest:            closed.Digest,
			BackendGeneration: closed.Binding.BackendGeneration,
			RuntimeID:         closed.Binding.RuntimeID,
		},
	}, nil
}
