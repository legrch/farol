package conversation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	saved "github.com/legrch/farol/modules/chat/app/services/conversation"
	"github.com/legrch/farol/transport/desktop"
)

// Saved exposes the owner of the saved conversation: what a start reads, what a
// finished task keeps and what a reset removes. None of them is concurrent, so
// the answers leave in the order of the changes. The desktop app shows the last
// one and sends nothing over an unknown one.
//
// An "ok" answer is done, a "refused" one wrote nothing and an "unknown" one may
// have written. No request names where the record is kept.
func Saved(service *saved.Service) map[string]desktop.Method {
	return map[string]desktop.Method{
		"chat.conversation.recover": recovery(service),
		"chat.conversation.retain":  retain(service),
		"chat.conversation.remove":  remove(service),
	}
}

// recovery is asked once, at the start of the app.
func recovery(service *saved.Service) desktop.Method {
	return effect("ChatSavedRecover", func(ctx context.Context, body wire.ChatSavedRecover) (*desktop.Outcome, error) {
		var command saved.RecoverCommand
		if body.FixtureOrigin != nil {
			command.FixtureOrigin = *body.FixtureOrigin
		}
		answer, err := service.Recover(ctx, command)
		if err != nil {
			return refusal(err)
		}
		out := told(answer.Known)
		if answer.Address != "" {
			out.Address = &answer.Address
		}
		return done(out)
	})
}
