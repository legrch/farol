package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var framing = invocation.Call[wire.ChatFrameAck, *chat.TurnFrameAcknowledged]{
	Response: "ChatFrameAckResult",
}

// AcknowledgeFrame says that the one frame of a sequence was taken, and
// none before it.
func (s *Server) AcknowledgeFrame(ctx context.Context, in *chat.TurnFrameAck) (*chat.TurnFrameAcknowledged, error) {
	out, err := s.turns.AcknowledgeFrame(ctx, turnsvc.AcknowledgeFrameCommand{
		Handle:   in.GetHandleId(),
		Sequence: in.GetSequence(),
	})
	if err != nil {
		return nil, err
	}
	return &chat.TurnFrameAcknowledged{Status: string(out.Status)}, nil
}
