package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// cancel issues the ticket a Cancel needs before it touches the page.
func cancel(service *owner.Service) desktop.Method {
	return effect("TaskRegistryTurn", func(ctx context.Context, body wire.TaskRegistryTurn) (*desktop.Outcome, error) {
		result, err := service.Cancel(ctx, owner.CancelCommand{ID: body.TaskId, TurnID: body.TurnId, Epoch: desktop.Uint(body.Epoch)})
		if err != nil {
			return refusal(err)
		}
		return desktop.ShapedResult("TaskRegistryTicket", wire.TaskRegistryTicket{Revision: desktop.Decimal(result.Revision), Ticket: result.Ticket}, nil)
	})
}

func cancelled(service *owner.Service) desktop.Method {
	return effect("TaskRegistryCancelled", func(ctx context.Context, body wire.TaskRegistryCancelled) (*desktop.Outcome, error) {
		result, err := service.Cancelled(ctx, owner.CancelledCommand{Ticket: body.Ticket, Epoch: desktop.Uint(body.Epoch), Result: registry.CancelResult(body.Result)})
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}
