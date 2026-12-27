package conversation

import (
	"context"

	saved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var removing = invocation.Call[wire.Empty, *chatv1.Saved]{
	Request: "Empty", Response: "ChatSaved", Ended: ended[wire.Empty], Result: answered,
}

// Remove is the owner's reset.
func (s *Server) Remove(ctx context.Context, _ *chatv1.SavedRemove) (*chatv1.Saved, error) {
	answer, err := s.saved.Remove(ctx, saved.RemoveCommand{})
	if err != nil {
		return nil, err
	}
	out := Message(answer.Known)
	out.Dismissed = optional(answer.Dismissed)
	return out, nil
}
