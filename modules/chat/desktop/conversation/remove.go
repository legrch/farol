package conversation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	saved "github.com/legrch/farol/modules/chat/app/services/conversation"
	"github.com/legrch/farol/transport/desktop"
)

// remove is the owner's reset.
func remove(service *saved.Service) desktop.Method {
	return effect("Empty", func(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
		answer, err := service.Remove(ctx, saved.RemoveCommand{})
		if err != nil {
			return refusal(err)
		}
		return done(told(answer.Known))
	})
}
