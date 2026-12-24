package operation

import (
	"context"

	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// recovery is chat.operation.recover, asked once for the shared journal and once
// for the deep tests at the start of the app. It answers what waits for
// delivery and sends nothing.
func recovery(service *ledger.Service) desktop.Method {
	return effect("ChatOperationRecover", func(ctx context.Context, body wire.ChatOperationRecover) (*desktop.Outcome, error) {
		var outstanding []operation.Record
		if body.Deep {
			answer, err := service.RecoverDeep(ctx, ledger.RecoverDeepCommand{})
			if err != nil {
				return refusal(err)
			}
			outstanding = answer.Outstanding
		} else {
			answer, err := service.Recover(ctx, ledger.RecoverCommand{Fresh: body.Fresh})
			if err != nil {
				return refusal(err)
			}
			if answer.Outstanding {
				outstanding = []operation.Record{answer.Record}
			}
		}
		records := make([]wire.ChatOperationRecord, len(outstanding))
		for i, each := range outstanding {
			records[i] = Record(each)
		}
		return done(wire.ChatOperationRecovered{Records: records})
	})
}
