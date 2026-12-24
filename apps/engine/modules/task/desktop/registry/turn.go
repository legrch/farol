package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func begin(service *owner.Service) desktop.Method {
	return effect("TaskRegistryTurn", func(ctx context.Context, body wire.TaskRegistryTurn) (*desktop.Outcome, error) {
		result, err := service.Begin(ctx, owner.BeginCommand{ID: body.TaskId, TurnID: body.TurnId, Epoch: desktop.Uint(body.Epoch)})
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}

func launch(service *owner.Service) desktop.Method {
	return effect("TaskRegistryTurn", func(ctx context.Context, body wire.TaskRegistryTurn) (*desktop.Outcome, error) {
		result, err := service.Launch(ctx, owner.LaunchCommand{ID: body.TaskId, TurnID: body.TurnId, Epoch: desktop.Uint(body.Epoch)})
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}

func settle(service *owner.Service) desktop.Method {
	return effect("TaskRegistrySettle", func(ctx context.Context, body wire.TaskRegistrySettle) (*desktop.Outcome, error) {
		result, err := service.Settle(ctx, owner.SettleCommand{ID: body.TaskId, TurnID: body.TurnId, Epoch: desktop.Uint(body.Epoch), Result: registry.TurnResult(body.Result)})
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}
