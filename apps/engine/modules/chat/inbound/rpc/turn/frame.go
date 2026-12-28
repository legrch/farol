package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var framing = invocation.Call[wire.ChatFrameAck, *chatv1.TurnFrameAcknowledged]{
	Request: "ChatFrameAck", Response: "ChatFrameAckResult", Ended: ended[wire.ChatFrameAck],
}

// AcknowledgeFrame says that the one frame of a sequence was taken, and
// none before it.
func (s *Server) AcknowledgeFrame(ctx context.Context, in *chatv1.TurnFrameAck) (*chatv1.TurnFrameAcknowledged, error) {
	out, err := s.turns.AcknowledgeFrame(ctx, turnsvc.AcknowledgeFrameCommand{Handle: in.GetHandleId(), Sequence: in.GetSequence()})
	if err != nil {
		return nil, err
	}
	return &chatv1.TurnFrameAcknowledged{Status: string(out.Status)}, nil
}
