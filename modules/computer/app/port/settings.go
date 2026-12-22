package port

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/ledger"
)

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
	// refusal and returns it.
	AdmitEdit(ctx context.Context, operation string, edit ledger.Edit) (ledger.Refusal, SettingsAdmission, error)
	// ReadEdit reads the operation's record for the observation of edit.
	ReadEdit(ctx context.Context, operation string, edit ledger.Edit) (SettingsRecord, error)
	// SettleEdit settles the finished record of exactly edit.
	SettleEdit(ctx context.Context, operation string, edit ledger.Edit) error
}

// SettingsAdmission is one admitted, pending edit. Finish ends it exactly
// once; observer, when not nil, is retained with the outcome.
type SettingsAdmission interface {
	Finish(ctx context.Context, outcome ledger.Outcome, observer SettingsObserver)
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
	OperationID, Workspace, Path string
	Generation                   uint64
}

// SettingsAnswer is the owner's answer to one edit or observation: the facts
// that decide whether it settles the record, and the disclosed response,
// which stays opaque here.
type SettingsAnswer struct {
	Phase, Publication string
	Response           any
}

// SettingsObserver reads the outcome of one original edit. It never repeats
// the effect.
type SettingsObserver interface {
	Observe(context.Context, SettingsObservation) (*SettingsAnswer, error)
}

// SettingsExecution is the one selected owner engine of an edit. Observer
// reads what the engine retained once executed; it holds none of the edit's
// text, because the record keeps it for the backend lifetime.
type SettingsExecution interface {
	Execute(context.Context) (*SettingsAnswer, error)
	Observer() SettingsObserver
}

// SettingsRequest is one decoded edit, judged in the order the edit asks.
type SettingsRequest interface {
	// Bound judges the encoded size and reads the Computer generation.
	Bound() (uint64, error)
	// Validate judges the owner's edit itself.
	Validate() error
	// Open selects the owner engine under the requested publication's
	// current approval. It performs no native effect.
	Open(ctx context.Context, generation uint64) (SettingsExecution, error)
}
