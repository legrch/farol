package turn

import (
	"context"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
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
	h, err := s.Get(in.HandleId)
	if err != nil {
		return envelope.InvalidRequest()
	}
	var out wire.ChatState
	err = h.Conversation.WithState(ctx, func(state conversation.State) error {
		out = wire.ChatState{Handle: h.Wire(), ConversationId: state.ConversationID, Phase: state.Phase, HasResult: state.HasResult, DeliveryAcknowledged: state.DeliveryAcknowledged, LifecycleSettled: state.LifecycleSettled, Released: state.Released, FollowReady: state.FollowReady}
		return nil
	})
	if busy(err) {
		return busyRead()
	}
	return envelope.ShapedResult("ChatState", out, err)
}
