package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// OtherKind identifies a validated record of another kind at the requested
// connector key. A reader can hide a foreign operation while preserving the
// existing failure for a wrong-kind lookup by the original client.
type OtherKind interface {
	error
	ForeignTo(identity.Client) bool
}

type MutationAdmissionStatus string

const (
	MutationAdmitted MutationAdmissionStatus = "admitted"
	MutationExisting MutationAdmissionStatus = "existing"
	// MutationHeld means a command already holds this edit's exact connector key.
	MutationHeld MutationAdmissionStatus = "held"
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
	AdmitMutation(context.Context, *mutation.State) (MutationAdmission, error)
	LoadMutation(context.Context, mutation.Identity) (*mutation.State, error)
	// Nil confirms exact durable terminal publication; an error is uncertain.
	// Result retention and client acknowledgement belong to the root journal.
	SaveMutation(context.Context, *mutation.State) error
}

// MutationJournal is the one journal of a root's writes and of its processes.
// Trusted composition selects it whole; each owner takes the part it uses.
type MutationJournal interface {
	MutationRepository
	ProcessJournal
}
