package conversation

import (
	"context"

	saved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// Saved exposes the owner of the saved conversation: what a start reads and what
// a reset removes. What a finished task keeps is chat.task.finish. None of them
// is concurrent, so the answers leave in the order of the changes. The desktop
// app shows the last one and sends nothing over an unknown one.
//
// An "ok" answer is done, a "refused" one wrote nothing and an "unknown" one may
// have written; a start that fails after it set its record aside is the one
// exception (the service's doc). No request names where the record is kept.
func Saved(service *saved.Service) map[string]desktop.Method {
	return map[string]desktop.Method{
		"chat.conversation.recover": recovery(service),
		"chat.conversation.remove":  remove(service),
	}
}

// recovery is asked at the start of the app, and once more after the window has
// the notice that a record was set aside.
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
		out := Told(answer.Known)
		if answer.Address != "" {
			out.Address = &answer.Address
		}
		if answer.SetAside {
			out.SetAside = &answer.SetAside
		}
		return done(out)
	})
}
