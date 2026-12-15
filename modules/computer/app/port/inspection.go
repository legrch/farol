package port

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// Closed inspections observe existing, closed Computer stores for trusted
// recovery composition. They create, repair, sync and delete nothing, and no
// value below conveys recovery, settlement, maintenance or process authority.
//
// Every visitor is required, trusted and synchronous. It runs exactly while the
// store holds its existing lock and pins, and the store's full final recheck
// follows it. A caller nests a mutation inspection inside an access visitor to
// keep the original access -> mutation lock order. Errors, including the
// visitor's, are returned unchanged with their original classification.

// ClosedAccessBinding is the exact profile, owner and Computer selection.
type ClosedAccessBinding struct{ ProfileID, OwnerID, ComputerID string }

type ClosedAccessStatus struct {
	Revision, Generation uint64
	ApprovalPresent      bool
}

// ClosedAccessInspection is the canonical selected snapshot's metadata only.
type ClosedAccessInspection struct {
	Binding ClosedAccessBinding
	Digest  [32]byte
	Status  ClosedAccessStatus
}

// ClosedMutationRoot is the qualified Computer root identity.
type ClosedMutationRoot struct {
	Path          string
	Device, Inode uint64
	OwnerUID      uint32
}

type ClosedMutationSelection struct{ OwnerID, ProfileID, ComputerID string }

// ClosedSettledRecord binds an independently selected key and stored-byte
// digest to the full immutable binding; the journal never expands the set.
type ClosedSettledRecord struct {
	Key, SHA256 string
	Binding     mutation.Binding
}

type ClosedPreservedRecord struct {
	Key, SHA256  string
	OutputParent string `json:",omitempty"`
	Identity     mutation.Identity
}

type ClosedOwnerRecord struct {
	Key, SHA256 string
	Binding     mutation.Binding
}

// ClosedRetainedRecord is one recorded historical observation, sorted by key.
type ClosedRetainedRecord struct {
	Key, SHA256 string
	Identity    mutation.Identity
}

// The fixed array sizes are the stores' exact closed record counts.
type ClosedSettledInspection struct {
	Root                            ClosedMutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        [2]ClosedRetainedRecord
}

type ClosedInterruptedInspection struct {
	Root                            ClosedMutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        [5]ClosedRetainedRecord
}

type ClosedPreservedInspection struct {
	Root                            ClosedMutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        []ClosedRetainedRecord
	ReservedProcesses               int
}

type ClosedEmptyInspection struct {
	Root                            ClosedMutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
}

type ClosedOwnerInspection struct {
	Root                            ClosedMutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        []ClosedRetainedRecord
}

// ClosedAccessInspector holds the existing access lock through visit and its
// full byte and identity recheck.
type ClosedAccessInspector interface {
	InspectAccess(ctx context.Context, root string, binding ClosedAccessBinding, expected [32]byte, visit func(ClosedAccessInspection) error) error
}

// ClosedMutationInspector holds the existing exclusive mutation writer lock
// through visit and its final recheck. InspectEmpty has no visitor and opens no
// writer lock. The machine-restart variant keeps its platform support.
type ClosedMutationInspector interface {
	InspectSettled(ctx context.Context, root ClosedMutationRoot, selection ClosedMutationSelection, expected []ClosedSettledRecord, visit func(ClosedSettledInspection) error) error
	InspectInterrupted(ctx context.Context, root ClosedMutationRoot, selection ClosedMutationSelection, expected []ClosedSettledRecord, visit func(ClosedInterruptedInspection) error) error
	InspectPreserved(ctx context.Context, root ClosedMutationRoot, selection ClosedMutationSelection, expected []ClosedPreservedRecord, visit func(ClosedPreservedInspection) error) error
	InspectPreservedAfterRestart(ctx context.Context, root ClosedMutationRoot, selection ClosedMutationSelection, expected []ClosedPreservedRecord, beforeBootSession string, visit func(ClosedPreservedInspection) error) error
	InspectClosedEmpty(ctx context.Context, root ClosedMutationRoot, visit func(ClosedEmptyInspection) error) error
	InspectOwner(ctx context.Context, root ClosedMutationRoot, selection ClosedMutationSelection, expected []ClosedOwnerRecord, visit func(ClosedOwnerInspection) error) error
	InspectEmpty(ctx context.Context, root ClosedMutationRoot) (*ClosedEmptyInspection, error)
}
