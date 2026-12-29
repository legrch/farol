package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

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
