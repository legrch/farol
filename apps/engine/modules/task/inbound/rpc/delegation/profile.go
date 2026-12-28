package delegation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Select composes the selected turn's facade inside Task's selection: build
// runs over the retained route and original client, and nothing is retained
// unless it succeeds. An absent lifetime is a refused input.
func Select(ctx context.Context, present bool, lifetime *profilesvc.Service, turn capability.ProfileTurn, build func(repo.SelectedJournal, clientport.ProfileClient, peerport.Authority) (*Ingress, error)) (*Ingress, error) {
	if !present {
		return nil, profilesvc.Refuse("TASK_RUNTIME_INPUT_INVALID")
	}
	var ingress *Ingress
	_, err := lifetime.Select(ctx, profilesvc.SelectCommand{Turn: turn,
		Build: func(route repo.SelectedJournal, client clientport.ProfileClient, authority peerport.Authority) (any, error) {
			built, err := build(route, client, authority)
			if err != nil {
				return nil, err
			}
			ingress = built
			return built.Control(), nil
		},
	})
	if err != nil {
		return nil, err
	}
	return ingress, nil
}

// ChatCodex is the provider of a Chat turn's task in a profile lifetime. The
// lifetime's write hook refuses a stop of such a task, and an admitted stop that
// is never sent stays unknown for good, so none is advertised. Whoever stops
// tasks of its own composes its service over the client itself. An absent
// provider stays absent.
func ChatCodex(provider clientport.Provider) clientport.Provider {
	if Missing(provider) {
		return provider
	}
	return chatCodex{provider}
}

type chatCodex struct{ clientport.Provider }

func (c chatCodex) Supports(ctx context.Context, binding task.Binding) (task.Capabilities, error) {
	out, err := c.Provider.Supports(ctx, binding)
	out.Cancel = false
	return out, err
}
