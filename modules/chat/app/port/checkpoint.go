package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/budget"
)

// CheckpointSource is the original live source one selection reads.
type CheckpointSource interface {
	// Read must return original immutable events under current disclosure authority.
	// Completed-only/text-only catalogues cannot satisfy this complete-source port.
	Read(context.Context, budget.Binding) (budget.Source, error)
	// Check pins the SAME activation, account, model and exact source head. It
	// never re-admits an old lease or derives authority from a SourceRef.
	Check(context.Context, budget.SourceRef) error
}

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
