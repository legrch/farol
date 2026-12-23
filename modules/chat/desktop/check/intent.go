package check

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/chat/app/services/check"
	"github.com/legrch/farol/transport/desktop"
)

// intent is chat.check.intent, the call the Send of a check waits for.
func intent(owner *service.Service) desktop.Method {
	return effect("ChatCheckIntent", func(ctx context.Context, body wire.ChatCheckIntent) (*desktop.Outcome, error) {
		answer, err := owner.Intent(ctx, service.IntentCommand{ID: body.OperationId})
		if err != nil {
			return refusal(err)
		}
		return done(wire.ChatCheckIntended{Granted: answer.Granted})
	})
}
