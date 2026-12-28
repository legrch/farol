package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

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
	Authority connector.Publication
}

// EditObservation names the original edit whose outcome is read.
type EditObservation struct{ WorkspaceID, RelativePath string }

// EditOutcomes makes the one edit of a saved pending publication and reads its
// outcome. Selection and request are original values, never reconstructed edits
// or a renewed attempt. A missing record is nil/error and is treated as unknown.
// There is no not_admitted seam: only a future exact live transport proof could
// add one.
type EditOutcomes interface {
	Execute(context.Context, EditSelection, EditInput) (*mutation.Outcome, error)
	Observe(context.Context, EditSelection, EditObservation) (*mutation.Outcome, error)
}

// SettingsEngine is the owner engine of the edits, over the owner's journal and
// native writer as they are when it is asked.
type SettingsEngine interface {
	// Open selects the engine of the one attempt of operation under the current
	// approval of the publication. It performs no native effect.
	Open(ctx context.Context, operation string, generation uint64, publication connector.Publication) (SettingsExecution, error)
	// Reader reads one original edit this lifetime keeps no record of, from the
	// journal alone. It needs no current write authority.
	Reader(operation string, generation uint64) (repo.SettingsObserver, error)
}

// SettingsExecution is the one selected owner engine of an edit. Observer
// reads what the engine retained once executed. Neither holds any of the edit's
// text, because the record keeps the observer for the backend lifetime.
type SettingsExecution interface {
	Execute(ctx context.Context, workspace string, edit mutation.Edit) (*mutation.Outcome, error)
	Observer() repo.SettingsObserver
}

// NothingStopped is the key of a context under which a change that takes access
// away is written while no stop is confirmed: the settings keep what may still
// run, as of unknown outcome. Any value marks it.
type NothingStopped struct{}
