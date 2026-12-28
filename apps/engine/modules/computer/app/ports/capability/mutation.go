package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// MutationOwners are the write owners trusted composition selected.
type MutationOwners struct {
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
	// Scratch is the self-test's, over the same files as Native.
	Scratch  store.ScratchWorkspace
	Digester client.MutationDigester
}

// CurrentMutationObservation authorizes metadata disclosure under the current
// authenticated connector, its original ceiling and current Computer policy.
// The stable profile identity comes from trusted composition. This port grants
// no execution, admission or lease renewal. It must check read access to the
// exact workspace/path and invoke inspect synchronously exactly once, serialized
// against connector withdrawal and policy changes. Entry and inspect perform no
// native IO and must not reenter those owners. Repository IO happens outside it.
type CurrentMutationObservation interface {
	WithMutationObservation(context.Context, mutation.Identity, string, string, func() error) error
}
