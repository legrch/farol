package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// SettingsEdits makes the one edit of a saved pending publication and reads its
// outcome. Selection and request are original values, never reconstructed edits
// or a renewed attempt. A missing record is nil/error and is treated as unknown.
// There is no not_admitted seam: only a future exact live transport proof could
// add one.
type SettingsEdits interface {
	Execute(context.Context, EditSelection, EditInput) (*mutation.Outcome, error)
	Observe(context.Context, EditSelection, EditObservation) (*mutation.Outcome, error)
}

// EditSelection carries the exact original preview identity from trusted root.
// Settings operation/profile/workspace/computer IDs must be lowercase UUIDv4.
// OwnerID is trusted composition identity and is not part of persisted pending.
type EditSelection struct {
	OperationID, OwnerID, ProfileID, ComputerID string
	ComputerGeneration                          uint64
}

// EditInput is one edit of a workspace, deliberately narrow: neither a write
// operation nor another engine is reached by it.
type EditInput struct {
	WorkspaceID string
	Operation   mutation.Edit
	// Authority is the publication the original Apply reserved. The delivery
	// sets it at dispatch and the edit is made under it alone.
	Authority wire.Publication
}

// EditObservation names the original edit whose outcome is read.
type EditObservation struct{ WorkspaceID, RelativePath string }
