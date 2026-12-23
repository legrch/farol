package operation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	ledger "github.com/legrch/farol/modules/chat/app/services/operation"
	"github.com/legrch/farol/transport/desktop"
)

// intent is chat.operation.intent, the call a Send waits for.
func intent(service *ledger.Service) desktop.Method {
	return effect("ChatOperationKey", func(ctx context.Context, body wire.ChatOperationKey) (*desktop.Outcome, error) {
		answer, err := service.Intent(ctx, ledger.IntentCommand{Journal: journal(body.Attempt), ID: body.OperationId})
		if err != nil {
			return refusal(err)
		}
		return done(wire.ChatOperationIntent{Record: record(answer.Record), Granted: answer.Granted})
	})
}
