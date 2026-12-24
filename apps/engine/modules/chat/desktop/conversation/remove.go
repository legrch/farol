package conversation

import (
	"context"

	saved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// remove is the owner's reset.
func remove(service *saved.Service) desktop.Method {
	return effect("Empty", func(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
		answer, err := service.Remove(ctx, saved.RemoveCommand{})
		if err != nil {
			return refusal(err)
		}
		out := Told(answer.Known)
		if answer.Dismissed != "" {
			out.Dismissed = &answer.Dismissed
		}
		return done(out)
	})
}
