package port

import "context"

// Chat's own values for the closed Computer inspections its recovery and
// inspection commands join with their Chat claims. Field names and shapes are
// part of the selected input bytes (stdin and the pending intent) and of the
// observations those commands project; keep them exact. None of these values
// conveys recovery, settlement, maintenance or process authority.

type ComputerAccessBinding struct{ ProfileID, OwnerID, ComputerID string }

type ComputerAccessStatus struct {
	Revision, Generation uint64
	ApprovalPresent      bool
}

// ComputerAccessInspection is the closed access snapshot's metadata only.
type ComputerAccessInspection struct {
	Binding ComputerAccessBinding
	Digest  [32]byte
	Status  ComputerAccessStatus
}

// ComputerRoot is the qualified Computer root identity.
type ComputerRoot struct {
	Path          string
	Device, Inode uint64
	OwnerUID      uint32
}

type ComputerSelection struct{ OwnerID, ProfileID, ComputerID string }

type ComputerMutationIdentity struct {
	OperationID, OwnerID, SessionID, TaskID string
	TaskEpoch                               uint64
	ParticipantID                           string
	Scope, ProfileID, ComputerID            string
}

type ComputerConnectorOrigin struct {
	BuildID, BackendGeneration, RuntimeID            string
	ConnectorGeneration                              uint64
	SessionID, TaskID, ParticipantID, TurnID, CallID string
	TaskEpoch, Generation                            uint64
	Operation                                        string
}

type ComputerDirectoryIdentity struct{ Device, Inode string }

type ComputerScratchBinding struct {
	RunID, Root, Leaf string
	RootIdentity      ComputerDirectoryIdentity
	ExpectedInventory string
}

// ComputerMutationBinding is the full immutable binding a selected record matches.
type ComputerMutationBinding struct {
	Identity                   ComputerMutationIdentity
	WorkspaceID, RequestDigest string
	ComputerGeneration         uint64
	RelativePath               string
	Connector                  ComputerConnectorOrigin
	Scratch                    ComputerScratchBinding
}

// ComputerSettledRecord is an independently selected key, stored-byte digest
// and binding; persisted records never discover or enlarge the selection.
type ComputerSettledRecord struct {
	Key, SHA256 string
	Binding     ComputerMutationBinding
}

type ComputerPreservedRecord struct {
	Key, SHA256 string
	// OutputParent binds a chunk to an independently selected process result.
	// Empty preserves the original per-operation selection contract.
	OutputParent string `json:",omitempty"`
	Identity     ComputerMutationIdentity
}

type ComputerOwnerRecord struct {
	Key, SHA256 string
	Binding     ComputerMutationBinding
}

type ComputerRetainedRecord struct {
	Key, SHA256 string
	Identity    ComputerMutationIdentity
}

type ComputerSettledInspection struct {
	Root                            ComputerRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        [2]ComputerRetainedRecord
}

type ComputerInterruptedInspection struct {
	Root                            ComputerRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        [5]ComputerRetainedRecord
}

type ComputerPreservedInspection struct {
	Root                            ComputerRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        []ComputerRetainedRecord
	ReservedProcesses               int
}

type ComputerEmptyInspection struct {
	Root                            ComputerRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
}

type ComputerOwnerInspection struct {
	Root                            ComputerRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        []ComputerRetainedRecord
}

// ComputerInspection is Chat's consumer port over Computer's closed store
// inspections. Each visitor is required and synchronous and runs while the
// store holds its existing lock and pins, before its final recheck. Callers
// keep the original lock order by calling a mutation inspection from inside the
// access visitor. Errors, including a visitor's, are returned unchanged. A
// non-empty beforeBootSession selects the machine-restart preserved inspection.
type ComputerInspection interface {
	InspectAccess(ctx context.Context, root string, binding ComputerAccessBinding, expected [32]byte, visit func(ComputerAccessInspection) error) error
	InspectSettled(ctx context.Context, root ComputerRoot, selection ComputerSelection, expected []ComputerSettledRecord, visit func(ComputerSettledInspection) error) error
	InspectInterrupted(ctx context.Context, root ComputerRoot, selection ComputerSelection, expected []ComputerSettledRecord, visit func(ComputerInterruptedInspection) error) error
	InspectPreserved(ctx context.Context, root ComputerRoot, selection ComputerSelection, expected []ComputerPreservedRecord, beforeBootSession string, visit func(ComputerPreservedInspection) error) error
	InspectClosedEmpty(ctx context.Context, root ComputerRoot, visit func(ComputerEmptyInspection) error) error
	InspectOwner(ctx context.Context, root ComputerRoot, selection ComputerSelection, expected []ComputerOwnerRecord, visit func(ComputerOwnerInspection) error) error
	InspectEmpty(ctx context.Context, root ComputerRoot) (*ComputerEmptyInspection, error)
}
