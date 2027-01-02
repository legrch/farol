package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ChatHandleRequest, *chatv1.TurnResult]{
	Response: "ChatResult",
}

// Result reads the result of a turn that has ended.
func (s *Server) Result(ctx context.Context, in *chatv1.TurnKey) (*chatv1.TurnResult, error) {
	out, err := s.turns.ReadTurn(ctx, turnsvc.ReadTurnQuery{Handle: in.GetHandleId()})
	if err != nil {
		return nil, err
	}
	v := out.Result
	return &chatv1.TurnResult{
		Handle:         handle(in.GetHandleId(), out.Binding),
		ConversationId: v.ProviderConversationID,
		UserTurnId:     v.ProviderUserTurnID,
		ReplyId:        v.ProviderReplyID,
		ResultId:       v.ResultID,
		Evidence:       Evidence(v.Evidence),
		Phase:          v.Phase,
		Outcome:        v.Outcome,
		Code:           v.Code,
		Text:           v.Text,
		Complete:       v.Complete,
		Acknowledged:   v.Acknowledged,
	}, nil
}
