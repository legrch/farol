package operation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	ledger "github.com/legrch/farol/modules/chat/app/services/operation"
	"github.com/legrch/farol/transport/desktop"
)

// acknowledge is chat.operation.acknowledge.
func acknowledge(service *ledger.Service) desktop.Method {
	return effect("ChatOperationKey", func(ctx context.Context, body wire.ChatOperationKey) (*desktop.Outcome, error) {
		answer, err := service.Acknowledge(ctx, ledger.AcknowledgeCommand{Journal: journal(body.Attempt), ID: body.OperationId})
		if err != nil {
			return refusal(err)
		}
		return done(record(answer.Record))
	})
}

// discard is chat.operation.discard: it gives up a preview that was never sent.
func discard(service *ledger.Service) desktop.Method {
	return effect("ChatOperationKey", func(ctx context.Context, body wire.ChatOperationKey) (*desktop.Outcome, error) {
		answer, err := service.Discard(ctx, ledger.DiscardCommand{Journal: journal(body.Attempt), ID: body.OperationId})
		if err != nil {
			return refusal(err)
		}
		return done(record(answer.Record))
	})
}
