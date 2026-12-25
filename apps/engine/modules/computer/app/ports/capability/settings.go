package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// SettingsExecution is the one selected owner engine of an edit. Observer
// reads what the engine retained once executed; it holds none of the edit's
// text, because the record keeps it for the backend lifetime.
type SettingsExecution interface {
	Execute(context.Context) (*repo.SettingsAnswer, error)
	Observer() repo.SettingsObserver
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

// NothingStopped is the key of a context under which a change that takes access
// away is written while no stop is confirmed: the settings keep what may still
// run, as of unknown outcome. Any value marks it.
type NothingStopped struct{}
