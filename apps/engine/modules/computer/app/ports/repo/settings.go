package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type AdmitEditResult struct {
	Refusal   ledger.Refusal
	Admission SettingsAdmission
}

// SettingsLedger is the operation ledger as one Settings edit and its
// observation use it. The record stays with the ledger's owner: the edit
// names its identity and hands over only the observer to retain.
type SettingsLedger interface {
	// CheckEdit is the early refusal; ledger.Admitted passes. It is only a
	// fast refusal: AdmitEdit decides again.
	CheckEdit(context.Context) (ledger.Refusal, error)
	// AdmitEdit inserts the pending record of edit and then claims the
	// operation ID. A refusal inserts and claims nothing and comes without an
	// admission. A refused claim leaves the record settled with the claim's
	// refusal and returns it alongside the error.
	AdmitEdit(context.Context, EditParams) (*AdmitEditResult, error)
	// ReadEdit reads the operation's record for the observation of edit.
	ReadEdit(context.Context, EditParams) (SettingsRecord, error)
	// SettleEdit settles the finished record of exactly edit.
	SettleEdit(context.Context, EditParams) error
}

type EditParams struct {
	Operation string
	Edit      ledger.Edit
}

// SettingsAdmission is one admitted, pending edit. Finish ends it exactly
// once; observer, when not nil, is retained with the outcome.
type SettingsAdmission interface {
	Finish(context.Context, SettingsFinishParams)
}

type SettingsFinishParams struct {
	Outcome  ledger.Outcome
	Observer SettingsObserver
}

// SettingsRecord is what an observation reads of a record: whether the
// operation has one and how it reads, and, only when it is readable, the
// observer and the failure it retained.
type SettingsRecord struct {
	Found    bool
	Read     ledger.SettingsRead
	Observer SettingsObserver
	Failure  error
}

// SettingsObservation is the exact original identity an observation reads.
type SettingsObservation struct {
	OperationID string
	Workspace   string
	Path        string
	Generation  uint64
}

// SettingsObserver reads the outcome of one original edit. It never repeats
// the effect.
type SettingsObserver interface {
	ObserveEdit(context.Context, SettingsObservation) (*mutation.Outcome, error)
}
