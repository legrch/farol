package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// SettingsEngine is the owner engine of the edits, over the owner's journal and
// native writer as they are when it is asked.
type SettingsEngine interface {
	// Open selects the engine of the one attempt of operation under the current
	// approval of the publication. It performs no native effect.
	Open(ctx context.Context, operation string, generation uint64, publication wire.Publication) (SettingsExecution, error)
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
