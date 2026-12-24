package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// remove is task.registry.close.
func remove(service *owner.Service) desktop.Method {
	return effect("TaskRegistryClose", func(ctx context.Context, body wire.TaskRegistryClose) (*desktop.Outcome, error) {
		result, err := service.Remove(ctx, owner.RemoveCommand{ID: body.TaskId, TurnID: body.TurnId})
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}
