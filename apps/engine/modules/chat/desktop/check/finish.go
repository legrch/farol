package check

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// finish is chat.check.finish: how the page of the check ended.
func finish(owner *service.Service, mapping Mapping) envelope.Method {
	return effect("ChatCheckFinish", func(ctx context.Context, body wire.ChatCheckFinish) (*envelope.Outcome, error) {
		// A count too large for int64 becomes negative, which no record holds.
		result := operation.Result{State: operation.State(body.State),
			Deltas: int64(envelope.Uint(body.DeltaCount)), Characters: int64(envelope.Uint(body.ObservedCharacters))}
		if body.Code != nil {
			result.Code = *body.Code
		}
		answer, err := owner.Finish(ctx, service.FinishCommand{ID: body.OperationId, Result: result})
		if err != nil {
			return refusal(err)
		}
		return done(mapping.Record(answer.Record))
	})
}
