package operation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	ledger "github.com/legrch/farol/modules/chat/app/services/operation"
	"github.com/legrch/farol/modules/chat/domain/operation"
	"github.com/legrch/farol/transport/desktop"
)

// prepare is chat.operation.prepare.
func prepare(service *ledger.Service) desktop.Method {
	return effect("ChatOperationPrepare", func(ctx context.Context, body wire.ChatOperationPrepare) (*desktop.Outcome, error) {
		answer, err := service.Prepare(ctx, ledger.PrepareCommand{
			Journal: journal(body.Attempt), ID: body.OperationId, Kind: operation.Kind(body.Kind),
		})
		if err != nil {
			return refusal(err)
		}
		return done(record(answer.Record))
	})
}
