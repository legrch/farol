package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var stating = invocation.Call[wire.ChatHandleRequest, *chatv1.TurnState]{
	Response: "ChatState",
}

// State reads the exact live owner. This is a projection, never a Send grant,
// delivery ACK, physical cleanup claim or reconstruction from a provider URL.
func (s *Server) State(ctx context.Context, in *chatv1.TurnKey) (*chatv1.TurnState, error) {
	out, err := s.turns.ReadTurnState(ctx, turnsvc.ReadTurnStateQuery{Handle: in.GetHandleId()})
	if err != nil {
		return nil, err
	}
	v := out.State
	return &chatv1.TurnState{
		Handle:               handle(in.GetHandleId(), out.Binding),
		ConversationId:       v.ProviderConversationID,
		Phase:                v.Phase,
		HasResult:            v.HasResult,
		DeliveryAcknowledged: v.DeliveryAcknowledged,
		LifecycleSettled:     v.LifecycleSettled,
		Released:             v.Released,
		FollowReady:          v.FollowReady,
	}, nil
}
