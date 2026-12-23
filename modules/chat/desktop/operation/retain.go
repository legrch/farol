package operation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	ledger "github.com/legrch/farol/modules/chat/app/services/operation"
	"github.com/legrch/farol/transport/desktop"
)

// retain is chat.operation.retain.
func retain(service *ledger.Service) desktop.Method {
	return effect("ChatOperationRetain", func(ctx context.Context, body wire.ChatOperationRetain) (*desktop.Outcome, error) {
		answer, err := service.Retain(ctx, ledger.RetainCommand{
			Journal: journal(body.Attempt), ID: body.OperationId,
			Result: result(body.Result), BeforeDispatch: body.BeforeDispatch,
		})
		if err != nil {
			return refusal(err)
		}
		return done(Record(answer.Record))
	})
}
