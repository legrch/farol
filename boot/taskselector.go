package boot

import (
	"context"
	"sync"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/app/services/profile"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/transport/desktop"
)

// NewTaskSelector joins Task's selector to the delegation surface. No production
// code calls it yet.
func NewTaskSelector(surface *TaskSurface) (*profile.Selector, error) {
	if surface == nil || surface.profile == nil {
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	return profile.NewSelector(surface.profile.lifetime, profile.SelectorDependencies{
		Gate: &sync.Mutex{}, NewID: desktop.NewID, ValidID: desktop.ValidID,
		Surface: func(ctx context.Context, turn port.ProfileTurn) (string, error) {
			selected := codexclient.SelectedProfile(turn.Selection)
			handle, err := surface.SelectCodex(ctx, CodexTaskTurn{Scope: turn.Scope, Selection: selected.Selection, Followup: selected.Followup,
				Authority: turn.Authority, Delivery: turn.Delivery, ChatHandle: turn.ChatHandle, Parent: controlct.Parent(turn.Parent)})
			if err != nil {
				return "", err
			}
			return handle.HandleId, nil
		},
	})
}
