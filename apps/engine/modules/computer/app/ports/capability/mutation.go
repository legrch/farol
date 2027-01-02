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

// CurrentMutationObservation authorizes metadata disclosure under the current
// authenticated connector, its original ceiling and current Computer policy.
// The stable profile identity comes from trusted composition. This port grants
// no execution, admission or lease renewal. It must check read access to the
// exact workspace/path and invoke inspect synchronously exactly once, serialized
// against connector withdrawal and policy changes. Entry and inspect perform no
// native IO and must not reenter those owners. Repository IO happens outside it.
type CurrentMutationObservation interface {
	Client() identity.Client
	WithMutationObservation(context.Context, mutation.Identity, string, string, func() error) error
}

// MutationEngine is the engine of one edit, as the connector's writes ask it.
type MutationEngine interface {
	// Attempt is the engine of the one attempt of the selected operation under
	// the lease. It neither admits it nor runs anything.
	Attempt(selected mutation.Selection, lease Execution) (MutationAttempt, error)
	// Observer reads an operation this lifetime retains no attempt of.
	Observer(owner mutation.Owner, current CurrentMutationObservation) (MutationObserver, error)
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

// MutationObserver reads the outcome of one original connector edit. It never
// repeats the effect.
type MutationObserver interface {
	Observe(ctx context.Context, workspaceID, relativePath string) (*mutation.ConnectorOutcome, error)
}
