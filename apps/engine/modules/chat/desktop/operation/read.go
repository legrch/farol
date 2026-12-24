package operation

import (
	"context"

	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// read is chat.operation.read. It permits nothing.
func read(service *ledger.Service) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.ChatOperationRead
		if !envelope.DecodeRead(r, "ChatOperationRead", &body) {
			return envelope.InvalidRequest()
		}
		answer, err := service.Read(ctx, ledger.ReadQuery{Journal: journal(body.Attempt)})
		if err != nil {
			return refusal(err)
		}
		if !answer.Found {
			return done(wire.ChatOperationFound{})
		}
		held := Record(answer.Record)
		return done(wire.ChatOperationFound{Record: &held})
	}}
}
