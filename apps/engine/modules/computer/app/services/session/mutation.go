package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ConfirmMutationSlotQuery names the slot a connector mutation request was
// routed to and the execution the request carries. Slot is nil for no slot.
type ConfirmMutationSlotQuery struct {
	Slot      SlotHandle
	Execution connector.Execution
}

// ConfirmMutationSlotResult confirms the slot; it carries nothing.
type ConfirmMutationSlotResult struct{}

// ConfirmMutationSlot confirms, under the admission, that the named slot is
// still the live connector incarnation the request's execution belongs to: it
// is the current slot, is neither closing nor startup-uncertain, reports
// exactly this execution, and the composition selected a write owner of this
// root. A request selects neither an owner nor a write lease; the original
// execution lease rechecks authority at the later effect and disclosure gates.
//
// The admission is released before the caller does any repository or native
// IO, so a confirmation proves the slot only as of the comparison. Every
// refusal is the Service's refusal and changes nothing.
func (s *Service[A]) ConfirmMutationSlot(ctx context.Context, q ConfirmMutationSlotQuery) (*ConfirmMutationSlotResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	current := s.current
	// A typed nil handle is not nil, so the current slot is checked first.
	if current == nil || q.Slot == nil || q.Slot != SlotHandle(current) || current.closing || current.startupUncertain || current.opened.Execution != q.Execution {
		return nil, s.unavailable()
	}
	if composition := s.home.Composition(); !composition.Write || composition.Foreign {
		return nil, s.unavailable()
	}
	return &ConfirmMutationSlotResult{}, nil
}

// Confirmation is the session as the edits and the commands of one slot ask
// whether a request's execution still names it. A nil Slot names none.
type Confirmation[A any] struct {
	Sessions *Service[A]
	Slot     *Slot[A]
}

// Confirm selects neither an owner nor a write lease: the slot is compared under
// the admission, which is released before repository or native IO. The original
// execution lease rechecks authority at the effect and disclosure gates.
func (c Confirmation[A]) Confirm(ctx context.Context, current connector.Execution) error {
	var named SlotHandle // stays nil for a nil slot; a typed nil is not nil
	if c.Slot != nil {
		named = c.Slot
	}
	_, err := c.Sessions.ConfirmMutationSlot(ctx, ConfirmMutationSlotQuery{Slot: named, Execution: current})
	return err
}
