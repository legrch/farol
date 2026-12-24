package check

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// begin is chat.check.begin: the check is recorded and its message given.
func begin(owner *service.Service) desktop.Method {
	return effect("ChatCheckBegin", func(ctx context.Context, body wire.ChatCheckBegin) (*desktop.Outcome, error) {
		answer, err := owner.Begin(ctx, service.BeginCommand{ID: body.OperationId, Kind: check.Kind(body.Test), App: body.AppName})
		if err != nil {
			return refusal(err)
		}
		return done(wire.ChatCheckBegun{Prompt: answer.Message})
	})
}
