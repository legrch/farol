// Package peer declares what Chat asks of Computer and the values of the
// Computer relay. None of them is a Computer or wire DTO.
package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

type ComputerSelection struct{ OwnerID, ProfileID, ComputerID string }

// ComputerInspection is Chat's consumer port over Computer's closed store
// inspections. Each visitor is required and synchronous and runs while the
// store holds its existing lock and pins, before its final recheck. Callers
// keep the original lock order by calling a mutation inspection from inside the
// access visitor. Errors, including a visitor's, are returned unchanged. A
// non-empty beforeBootSession selects the machine-restart preserved inspection.
type ComputerInspection interface {
	InspectAccess(ctx context.Context, root string, binding recovery.ComputerAccessBinding, expected [32]byte, visit func(recovery.ComputerAccessInspection) error) error
	InspectSettled(ctx context.Context, root recovery.ComputerRoot, selection ComputerSelection, expected []recovery.ComputerSettledRecord, visit func(recovery.ComputerSettledInspection) error) error
	InspectInterrupted(ctx context.Context, root recovery.ComputerRoot, selection ComputerSelection, expected []recovery.ComputerSettledRecord, visit func(recovery.ComputerInterruptedInspection) error) error
	InspectPreserved(ctx context.Context, root recovery.ComputerRoot, selection ComputerSelection, expected []recovery.ComputerPreservedRecord, beforeBootSession string, visit func(recovery.ComputerPreservedInspection) error) error
	InspectClosedEmpty(ctx context.Context, root recovery.ComputerRoot, visit func(recovery.ComputerEmptyInspection) error) error
	InspectOwner(ctx context.Context, root recovery.ComputerRoot, selection ComputerSelection, expected []recovery.ComputerOwnerRecord, visit func(recovery.ComputerOwnerInspection) error) error
	InspectEmpty(ctx context.Context, root recovery.ComputerRoot) (*recovery.ComputerEmptyInspection, error)
}
