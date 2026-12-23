package operation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	ledger "github.com/legrch/farol/modules/chat/app/services/operation"
	"github.com/legrch/farol/transport/desktop"
)

// intent is chat.operation.intent, the call the Send of a deep test waits for.
func intent(service *ledger.Service) desktop.Method {
	return effect("ChatOperationKey", func(ctx context.Context, body wire.ChatOperationKey) (*desktop.Outcome, error) {
		if body.Attempt == nil {
			return desktop.InvalidRequest()
		}
		answer, err := service.Intent(ctx, ledger.IntentCommand{Journal: journal(body.Attempt), ID: body.OperationId})
		if err != nil {
			return refusal(err)
		}
		return done(wire.ChatOperationIntent{Record: Record(answer.Record), Granted: answer.Granted})
	})
}
