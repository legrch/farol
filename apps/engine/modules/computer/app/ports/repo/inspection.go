package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

// Closed inspections observe existing, closed Computer stores for trusted
// recovery composition. They create, repair, sync and delete nothing, and no
// value they exchange conveys recovery, settlement, maintenance or process
// authority.
//
// Every visitor is required, trusted and synchronous. It runs exactly while the
// store holds its existing lock and pins, and the store's full final recheck
// follows it. A caller nests a mutation inspection inside an access visitor to
// keep the original access -> mutation lock order. Errors, including the
// visitor's, are returned unchanged with their original classification.

// ClosedAccessInspector holds the existing access lock through visit and its
// full byte and identity recheck.
type ClosedAccessInspector interface {
	InspectAccess(ctx context.Context, root string, binding inspection.AccessBinding, expected [32]byte, visit func(inspection.AccessInspection) error) error
}

// ClosedMutationInspector holds the existing exclusive mutation writer lock
// through visit and its final recheck. InspectEmpty has no visitor and opens no
// writer lock. The machine-restart variant keeps its platform support.
type ClosedMutationInspector interface {
	InspectSettled(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.SettledRecord, visit func(inspection.SettledInspection) error) error
	InspectInterrupted(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.SettledRecord, visit func(inspection.InterruptedInspection) error) error
	InspectPreserved(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.PreservedRecord, visit func(inspection.PreservedInspection) error) error
	InspectPreservedAfterRestart(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.PreservedRecord, beforeBootSession string, visit func(inspection.PreservedInspection) error) error
	InspectClosedEmpty(ctx context.Context, root inspection.MutationRoot, visit func(inspection.EmptyInspection) error) error
	InspectOwner(ctx context.Context, root inspection.MutationRoot, selection inspection.MutationSelection, expected []inspection.OwnerRecord, visit func(inspection.OwnerInspection) error) error
	InspectEmpty(ctx context.Context, root inspection.MutationRoot) (*inspection.EmptyInspection, error)
}
