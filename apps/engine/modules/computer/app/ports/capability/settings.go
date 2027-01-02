package capability

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// RecoveryDisplay receives a public settlement identity, or nil.
type RecoveryDisplay interface {
	ShowRecovery(*connector.KeyRecovery)
}

// SettingsRecord is the owner of the settings document as a neighbour asks it.
type SettingsRecord interface {
	// Current is the document the owner shows, nil where it shows none. It waits
	// for no turn.
	Current(context.Context) *document.Object
	// Record makes one change. It answers what became of it, never an error.
	Record(context.Context, request.Change) connector.Recorded
}

type SettingsOpenParams struct {
	Operation   string
	Generation  uint64
	Publication identity.Publication
}

type ReaderParams struct {
	Operation  string
	Generation uint64
}

// SettingsEngine is the owner engine of the edits, over the owner's journal and
// native writer as they are when it is asked.
type SettingsEngine interface {
	// Open selects the engine of the one attempt of operation under the current
	// approval of the publication. It performs no native effect.
	Open(context.Context, SettingsOpenParams) (SettingsExecution, error)
	// Reader reads one original edit this lifetime keeps no record of, from the
	// journal alone. It needs no current write authority.
	Reader(ReaderParams) (repoport.SettingsObserver, error)
}

type SettingsExecutionExecuteParams struct {
	Workspace string
	Edit      mutation.Edit
}

// SettingsExecution is the one selected owner engine of an edit. Observer
// reads what the engine retained once executed. Neither holds any of the edit's
// text, because the record keeps the observer for the backend lifetime.
type SettingsExecution interface {
	Execute(context.Context, SettingsExecutionExecuteParams) (*mutation.Outcome, error)
	Observer() repoport.SettingsObserver
}

// NothingStopped is the key of a context under which a change that takes access
// away is written while no stop is confirmed: the settings keep what may still
// run, as of unknown outcome. Any value marks it.
type NothingStopped struct{}

// ByOwner is the key of a context under which what is announced and made is the
// owner's own write: what it takes away is marked until it is saved. Any value
// marks it.
type ByOwner struct{}
