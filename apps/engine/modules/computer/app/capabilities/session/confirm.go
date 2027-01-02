package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Confirmation is the session as the edits and the commands of one slot ask
// whether a request's execution still names it. A nil Slot names none.
type Confirmation[A any] struct {
	Sessions *Capability[A]
	Slot     *Slot[A]
}

// Confirm selects neither an owner nor a write lease: the slot is compared under
// the admission, which is released before repository or native IO. The original
// execution lease rechecks authority at the effect and disclosure gates.
func (c Confirmation[A]) Confirm(ctx context.Context, current identity.Execution) error {
	var named SlotHandle // stays nil for a nil slot; a typed nil is not nil
	if c.Slot != nil {
		named = c.Slot
	}
	return c.Sessions.confirmMutationSlot(ctx, named, current)
}

// confirmMutationSlot confirms, under the admission, that the named slot is
// still the live connector incarnation the request's execution belongs to: it
// is the current slot, is neither closing nor startup-uncertain, reports
// exactly this execution, and the composition selected a write owner of this
// root. A request selects neither an owner nor a write lease; the original
// execution lease rechecks authority at the later effect and disclosure gates.
//
// The admission is released before the caller does any repository or native
// IO, so a confirmation proves the slot only as of the comparison. Every
// refusal is the Capability's refusal and changes nothing. named is the slot the
// request was routed to, nil for none, and execution the one it carries.
func (s *Capability[A]) confirmMutationSlot(ctx context.Context, named SlotHandle, execution identity.Execution) error {
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.admission.Leave()
	current := s.current
	// A typed nil handle is not nil, so the current slot is checked first.
	if current == nil || named == nil || named != SlotHandle(current) || current.closing || current.startupUncertain || current.opened.Execution != execution {
		return workspace.Unavailable()
	}
	if composition := s.home.Composition(); !composition.Write || composition.Foreign {
		return workspace.Unavailable()
	}
	return nil
}
