package capability

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/budget"
)

// PlanItem is a detached producer projection, not a shared INFERENCE contract.
// Field order/casing matches the ordered InputHash representation at the pinned
// consumer. The integration owner must explicitly map every field and sidecar.
type PlanItem struct{ Kind, Role, Content, CallID, Name, Arguments string }

// PlanReceipt binds budget reservations and original identity independently of
// hashes of identical provider text. It is correlation data, never an IO grant.
type PlanReceipt struct {
	CheckpointID, OperationID             string
	Source                                budget.SourceRef
	Policy                                budget.Policy
	InputHash, ProviderHash, IdentityHash string
	Usage, InputUsage                     budget.Metrics
	EstimatedTokens, TokenLimit           uint64
}

// PlanView is one detached read of a retained plan materialization.
type PlanView struct {
	Items                   []PlanItem
	InputJSON, ProviderJSON []byte
	Window                  budget.Window
	Receipt                 PlanReceipt
}

// PlanMaterialization is a retained plan whose every View rechecks the original
// source lease. Present reports a typed nil plan, which is an absent one.
type PlanMaterialization interface {
	Present() bool
	View(context.Context) (PlanView, error)
}

// HistoryItem is an explicit Responses-style history item, not a Browser
// document. Source event IDs remain in the materialized window, since vendors
// have distinct ID grammars and callers must not rewrite originals into invented
// provider IDs.
type HistoryItem struct {
	Type      string
	Role      string
	Content   []HistoryText
	CallID    string
	Name      string
	Arguments string
	Output    *string
}

type HistoryText struct{ Type, Text string }

// HistoryBody is one explicit history request.
type HistoryBody struct {
	Model string
	Input []HistoryItem
	Store bool
}

// CheckpointCodec owns the bytes of checkpoints and of the requests built from
// them. They are hashed, measured against limits and compared with stored
// digests, so one value always has the same bytes.
type CheckpointCodec interface {
	// Encode writes one checkpoint as it is published and hashed.
	Encode(budget.Checkpoint) ([]byte, error)
	// Decode reads exactly one stored checkpoint and refuses unknown fields.
	Decode([]byte) (budget.Checkpoint, error)
	// WindowSize is the encoded size of a retained window.
	WindowSize(budget.Window) int
	// ValidArguments reports whether a retained call's arguments can be replayed.
	ValidArguments(string) bool
	// Summary quotes an untrusted summary as data.
	Summary(budget.Summary) string
	// Output quotes one original result together with its classified outcome.
	Output(budget.Event) string
	// History writes the explicit history request.
	History(HistoryBody) ([]byte, error)
	// PlanItems writes the flat input a plan's input hash binds.
	PlanItems([]PlanItem) ([]byte, error)
	// PlanRequest writes the provider envelope of the same items.
	PlanRequest(model, effort string, items []PlanItem) ([]byte, error)
	// PlanIdentity writes the receipt a plan's identity hash binds.
	PlanIdentity(PlanReceipt) []byte
}
