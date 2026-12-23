package conversation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	saved "github.com/legrch/farol/modules/chat/app/services/conversation"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	"github.com/legrch/farol/transport/desktop"
)

// retain takes how one finished task ended and what its page showed.
func retain(service *saved.Service) desktop.Method {
	return effect("ChatSavedRetain", func(ctx context.Context, body wire.ChatSavedRetain) (*desktop.Outcome, error) {
		answer, err := service.Retain(ctx, saved.RetainCommand{
			OperationID: body.OperationId, Outcome: conversation.Outcome(body.Outcome),
			Routed: body.Routed, Address: body.Address,
		})
		if err != nil {
			return refusal(err)
		}
		return done(told(answer.Known))
	})
}
