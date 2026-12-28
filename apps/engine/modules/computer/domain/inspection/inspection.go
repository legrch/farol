// Package inspection holds what a read of existing, closed Computer stores
// observed and the selection it was asked for. No value conveys recovery,
// settlement, maintenance or process authority.
package inspection

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// AccessBinding is the exact profile, owner and Computer selection.
type AccessBinding struct{ ProfileID, OwnerID, ComputerID string }

type AccessStatus struct {
	Revision, Generation uint64
	ApprovalPresent      bool
}

// AccessInspection is the canonical selected snapshot's metadata only.
type AccessInspection struct {
	Binding AccessBinding
	Digest  [32]byte
	Status  AccessStatus
}

// MutationRoot is the qualified Computer root identity.
type MutationRoot struct {
	Path          string
	Device, Inode uint64
	OwnerUID      uint32
}

type MutationSelection struct{ OwnerID, ProfileID, ComputerID string }

// SettledRecord binds an independently selected key and stored-byte
// digest to the full immutable binding; the journal never expands the set.
type SettledRecord struct {
	Key, SHA256 string
	Binding     mutation.Binding
}

type PreservedRecord struct {
	Key, SHA256  string
	OutputParent string
	Identity     mutation.Identity
}

type OwnerRecord struct {
	Key, SHA256 string
	Binding     mutation.Binding
}

// RetainedRecord is one recorded historical observation, sorted by key.
type RetainedRecord struct {
	Key, SHA256 string
	Identity    mutation.Identity
}

// The fixed array sizes are the stores' exact closed record counts.
type SettledInspection struct {
	Root                            MutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        [2]RetainedRecord
}

type InterruptedInspection struct {
	Root                            MutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        [5]RetainedRecord
}

type PreservedInspection struct {
	Root                            MutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        []RetainedRecord
	ReservedProcesses               int
}

type EmptyInspection struct {
	Root                            MutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
}

type OwnerInspection struct {
	Root                            MutationRoot
	MutationsDevice, MutationsInode uint64
	LockDevice, LockInode           uint64
	Retained                        []RetainedRecord
}
