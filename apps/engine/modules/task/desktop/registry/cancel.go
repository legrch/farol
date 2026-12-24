package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// cancel issues the ticket a Cancel needs before it touches the page.
func cancel(service *owner.Service) envelope.Method {
	return effect("TaskRegistryTurn", func(ctx context.Context, body wire.TaskRegistryTurn) (*envelope.Outcome, error) {
		result, err := service.Cancel(ctx, owner.CancelCommand{ID: body.TaskId, TurnID: body.TurnId, Epoch: envelope.Uint(body.Epoch)})
		if err != nil {
			return refusal(err)
		}
		return envelope.ShapedResult("TaskRegistryTicket", wire.TaskRegistryTicket{Revision: envelope.Decimal(result.Revision), Ticket: result.Ticket}, nil)
	})
}

func cancelled(service *owner.Service) envelope.Method {
	return effect("TaskRegistryCancelled", func(ctx context.Context, body wire.TaskRegistryCancelled) (*envelope.Outcome, error) {
		result, err := service.Cancelled(ctx, owner.CancelledCommand{Ticket: body.Ticket, Epoch: envelope.Uint(body.Epoch), Result: registry.CancelResult(body.Result)})
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}
