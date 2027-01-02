package conversation

import (
	"context"

	conversationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var recovering = invocation.Call[wire.ChatSavedRecover, *chatv1.Saved]{
	Response: "ChatSaved",
	Ended:    ended[wire.ChatSavedRecover],
}

// Recover is asked at the start of the app, and once more after the window has the
// notice that a record was set aside.
func (s *Server) Recover(ctx context.Context, in *chatv1.SavedRecover) (*chatv1.Saved, error) {
	answer, err := s.conversations.RecoverConversation(ctx, conversationsvc.RecoverConversationCommand{FixtureOrigin: in.GetFixtureOrigin()})
	if err != nil {
		return nil, err
	}
	out := Message(answer.Known)
	out.Address = optional(answer.Address)
	if answer.SetAside {
		out.SetAside = &answer.SetAside
	}
	return out, nil
}
