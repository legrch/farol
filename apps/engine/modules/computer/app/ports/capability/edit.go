package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type SettingsEditsExecuteParams struct {
	Selected mutation.SettingsSelection
	Input    EditInput
}

type SettingsEditsObserveParams struct {
	Selected    mutation.SettingsSelection
	Observation EditObservation
}

// SettingsEdits makes the one edit of a saved pending publication and reads its
// outcome. Selection and request are original values, never reconstructed edits
// or a renewed attempt. A missing record is nil/error and is treated as unknown.
// There is no not_admitted seam: only a future exact live transport proof could
// add one.
type SettingsEdits interface {
	Execute(context.Context, SettingsEditsExecuteParams) (*mutation.Outcome, error)
	Observe(context.Context, SettingsEditsObserveParams) (*mutation.Outcome, error)
}

// EditInput is one edit of a workspace, deliberately narrow: neither a write
// operation nor another engine is reached by it.
type EditInput struct {
	WorkspaceID string
	Operation   mutation.Edit
	// Authority is the publication the original Apply reserved. The delivery
	// sets it at dispatch and the edit is made under it alone.
	Authority identity.Publication
}

// EditObservation names the original edit whose outcome is read.
type EditObservation struct {
	WorkspaceID  string
	RelativePath string
}
