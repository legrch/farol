package delegation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
)

// Select composes the selected turn's facade inside Task's selection: build
// runs over the retained route and original client, and nothing is retained
// unless it succeeds. An absent lifetime is a refused input.
func Select(ctx context.Context, present bool, lifetime *profilesvc.Service, turn capability.ProfileTurn, build func(repo.SelectedJournal, clientport.ProfileClient, peerport.Authority) (*Ingress, error)) (*Ingress, error) {
	if !present {
		return nil, profilesvc.Refuse("TASK_RUNTIME_INPUT_INVALID")
	}
	var ingress *Ingress
	selection := profilesvc.Selection{Lifetime: lifetime, Turn: turn,
		Build: func(route repo.SelectedJournal, client clientport.ProfileClient, authority peerport.Authority) (any, error) {
			built, err := build(route, client, authority)
			if err != nil {
				return nil, err
			}
			ingress = built
			return built.Control(), nil
		},
	}
	_, err := selection.Select(ctx, profilesvc.SelectCommand{})
	if err != nil {
		return nil, err
	}
	return ingress, nil
}
