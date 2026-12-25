package check

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// begin is chat.check.begin: the check is recorded and its message given.
func begin(owner *service.Service) envelope.Method {
	return effect("ChatCheckBegin", func(ctx context.Context, body wire.ChatCheckBegin) (*envelope.Outcome, error) {
		command := service.BeginCommand{ID: body.OperationId, Kind: check.Kind(body.Test)}
		if body.AppName != nil {
			command.App = *body.AppName
		}
		answer, err := owner.Begin(ctx, command)
		if err != nil {
			return refusal(err)
		}
		return done(wire.ChatCheckBegun{Prompt: answer.Message, AppName: answer.App})
	})
}
