package operation

import (
	"context"

	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// acknowledge is chat.operation.acknowledge.
func acknowledge(service *ledger.Service) desktop.Method {
	return effect("ChatOperationKey", func(ctx context.Context, body wire.ChatOperationKey) (*desktop.Outcome, error) {
		answer, err := service.Acknowledge(ctx, ledger.AcknowledgeCommand{Journal: journal(body.Attempt), ID: body.OperationId})
		if err != nil {
			return refusal(err)
		}
		return done(Record(answer.Record))
	})
}
