package capability

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// MutationOwners are the write owners trusted composition selected.
type MutationOwners struct {
	Repository repoport.MutationJournal
	Native     clientport.MutableWorkspace
	Digester   clientport.MutationDigester
}

type WithMutationObservationParams struct {
	Identity     mutation.Identity
	WorkspaceID  string
	RelativePath string
	Inspect      func() error
}

// CurrentMutationObservation authorizes metadata disclosure under the current
// authenticated connector, its original ceiling and current Computer policy.
// The stable profile identity comes from trusted composition. This port grants
// no execution, admission or lease renewal. It must check read access to the
// exact workspace/path and invoke Inspect synchronously exactly once, serialized
// against connector withdrawal and policy changes. Entry and Inspect perform no
// native IO and must not reenter those owners. Repository IO happens outside it.
type CurrentMutationObservation interface {
	Client() identity.Client
	WithMutationObservation(context.Context, WithMutationObservationParams) error
}

type AttemptParams struct {
	Selected mutation.Selection
	Lease    Execution
}

type MutationEngineObserverParams struct {
	Owner   mutation.Owner
	Current CurrentMutationObservation
}

// MutationEngine is the engine of one edit, as the connector's writes ask it.
type MutationEngine interface {
	// Attempt is the engine of the one attempt of the selected operation under
	// the lease. It neither admits it nor runs anything.
	Attempt(AttemptParams) (MutationAttempt, error)
	// Observer reads an operation this lifetime retains no attempt of.
	Observer(MutationEngineObserverParams) (MutationObserver, error)
}

// MutationAttempt is the one selected engine of a connector's edit.
type MutationAttempt interface {
	// Check qualifies the pinned target under the lease, without any intent.
	Check(context.Context, folder.Edit) error
	Execute(context.Context, folder.Edit) (*mutation.ConnectorOutcome, error)
	// RefusedAsHeld reports that the attempt ran nothing because the journal
	// already held the operation under another binding.
	RefusedAsHeld() bool
	// Observer reads what the attempt retained.
	Observer(CurrentMutationObservation) (MutationObserver, error)
}

type MutationObserveParams struct {
	WorkspaceID  string
	RelativePath string
}

// MutationObserver reads the outcome of one original connector edit. It never
// repeats the effect.
type MutationObserver interface {
	Observe(context.Context, MutationObserveParams) (*mutation.ConnectorOutcome, error)
}

type SettingsWriters interface {
	SettingsEngine() SettingsEngine
	Sizes() clientport.MutationDigester
}
type MutationWriters interface {
	Engine() MutationEngine
	Digester() clientport.MutationDigester
}
