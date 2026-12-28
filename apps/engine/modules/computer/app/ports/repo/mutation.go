package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type MutationAdmissionStatus string

const (
	MutationAdmitted MutationAdmissionStatus = "admitted"
	MutationExisting MutationAdmissionStatus = "existing"
)

type MutationAdmission struct {
	Status MutationAdmissionStatus
	Record *mutation.State
}

// Repository owns atomic same-identity admission and immutable terminal storage.
// Only prepared records can be admitted. Existing records (including prepared)
// are never execution permission. Values are independent copies. Admit must not
// report admitted before durable publication; unavailable/uncertain publication
// is an error, never absence. Recovery may observe the SAME key, never retry it.
type MutationRepository interface {
	Admit(context.Context, *mutation.State) (MutationAdmission, error)
	Load(context.Context, mutation.Identity) (*mutation.State, error)
	// Nil confirms exact durable terminal publication; an error is uncertain.
	// Result retention and client acknowledgement belong to the root journal.
	Save(context.Context, *mutation.State) error
}

// ScratchRepository is the mutation journal as the owner of a self-test's
// scratch folder uses it: the creation and each of its cleanups are records of
// this one journal, which binds a cleanup to its durable creation.
type ScratchRepository interface {
	MutationRepository
	ScratchCleanupRepository
	ScratchFileCleanupRepository
}

// MutationJournal is the one journal of a root's writes, of its processes and of
// its self-tests. Trusted composition selects it whole; each owner takes the
// part it uses.
type MutationJournal interface {
	ScratchRepository
	ProcessJournal
	SelfTestRepository
	SelfTestHistoryRepository
	SelfTestMarkerRepository
	SelfTestMarkerHistoryRepository
}

// RetiredMutations are the mutation records an earlier release left under the
// launch root. Nothing writes them any more.
type RetiredMutations interface {
	// Settled says whether each of them is completed or failed. False, and an
	// error, are each something other than settled.
	Settled(context.Context) (bool, error)
}
