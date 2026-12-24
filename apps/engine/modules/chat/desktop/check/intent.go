package check

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// intent is chat.check.intent, the call the Send of a check waits for.
func intent(owner *service.Service) envelope.Method {
	return effect("ChatCheckIntent", func(ctx context.Context, body wire.ChatCheckIntent) (*envelope.Outcome, error) {
		answer, err := owner.Intent(ctx, service.IntentCommand{ID: body.OperationId})
		if err != nil {
			return refusal(err)
		}
		return done(wire.ChatCheckIntended{Granted: answer.Granted})
	})
}
