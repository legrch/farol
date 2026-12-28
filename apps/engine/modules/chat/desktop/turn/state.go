package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Read the exact live owner. This is a projection, never a Send grant, delivery
// ACK, physical cleanup claim or reconstruction from a provider URL.
func (s *Ingress) serveState(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatHandleRequest
	if r.OperationID != "" || envelope.DecodeBody(r, "ChatHandleRequest", &in) != nil {
		return envelope.InvalidRequest()
	}
	out, err := s.turns.State(ctx, turnsvc.StateQuery{Handle: in.HandleId})
	if err != nil {
		return unread("ChatState", err)
	}
	v := out.State
	return envelope.ShapedResult("ChatState", wire.ChatState{Handle: wireHandle(in.HandleId, out.Binding), ConversationId: v.ProviderConversationID, Phase: v.Phase, HasResult: v.HasResult, DeliveryAcknowledged: v.DeliveryAcknowledged, LifecycleSettled: v.LifecycleSettled, Released: v.Released, FollowReady: v.FollowReady}, nil)
}
