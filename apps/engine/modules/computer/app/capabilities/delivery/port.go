// Package delivery owns the Settings edits: the delivery of a pending edit,
// which saves it before it is sent, and the one attempt and observation of the
// edit itself. It owns no settings database and no engine: those stay behind
// ports.
package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Selection carries the exact original preview identity from trusted root.
// Settings operation/profile/workspace/computer IDs must be lowercase UUIDv4.
// OwnerID is trusted composition identity and is not part of persisted pending.
type Selection struct {
	OperationID, OwnerID, ProfileID, ComputerID string
	ComputerGeneration                          uint64
}

// EditInput is one edit of a workspace, deliberately narrow: neither a write
// operation nor another engine is reached by it.
type EditInput struct {
	WorkspaceID string
	Operation   Edit
	// Authority is the publication the original Apply reserved. The delivery
	// sets it at dispatch and the edit is made under it alone.
	Authority wire.Publication
}

// Observation names the original edit whose outcome is read.
type Observation struct{ WorkspaceID, RelativePath string }

type (
	Edit          = state.Edit
	TextEdit      = state.TextEdit
	Outcome       = state.Outcome
	EffectReceipt = state.EffectReceipt
	Failure       = state.OutcomeFailure
)

// editor makes the one edit of a saved pending publication and reads its
// outcome. Selection and request are original values, never reconstructed edits
// or a renewed attempt. A missing record is nil/error and is treated as unknown.
// There is no not_admitted seam: only a future exact live transport proof could
// add one.
type editor interface {
	Execute(context.Context, Selection, EditInput) (*Outcome, error)
	Observe(context.Context, Selection, Observation) (*Outcome, error)
}

// Gate serializes one owner. Ports execute under it and must not reenter.
type Gate interface {
	Lock()
	Unlock()
}

// The store of the pending edit is a port that its neighbour answers; these are
// its names inside this package.
type (
	Identity    = delivery.Identity
	Pending     = delivery.Pending
	Snapshot    = delivery.Snapshot
	Change      = delivery.Change
	Publication = delivery.Publication
	SaveResult  = delivery.Saved
	Store       = repo.DeliveryStore
)

const (
	Committed          = delivery.Committed
	NotWritten         = delivery.NotWritten
	PublicationUnknown = delivery.Unknown
)

// IdentityOf names the delivery owner before the store supplies a generation.
func IdentityOf(root authority.PublicationIdentity) Identity {
	return Identity{OwnerID: root.OwnerID, ProfileID: root.ProfileID, ComputerID: root.ComputerID}
}
