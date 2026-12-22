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
