package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ProfileBuild composes one turn's runtime over the retained route and original
// client and returns its control facade, which the lifetime keeps opaque.
type ProfileBuild func(repo.SelectedJournal, client.ProfileClient, peer.Authority) (any, error)

// ProfileTurn is a trusted turn selection, never a renderer or wire body.
type ProfileTurn struct {
	Scope      task.CurrentBinding
	Selection  client.ProfileSelection
	Authority  peer.Authority
	Delivery   peer.Delivery
	Parent     task.Parent
	ChatHandle string
}

// ProfileSurface checks the selection after composition and before publishing its address.
type ProfileSurface func(context.Context, ProfileTurn, func() error) (string, error)
