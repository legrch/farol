package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var acknowledging = invocation.Call[wire.ChatResultAck, *chatv1.TurnResultAcknowledged]{
	Request: "ChatResultAck", Response: "Empty", Ended: ended[wire.ChatResultAck],
}

// AcknowledgeResult says that the result of a turn was delivered.
func (s *Server) AcknowledgeResult(ctx context.Context, in *chatv1.TurnResultAck) (*chatv1.TurnResultAcknowledged, error) {
	if _, err := s.turns.Acknowledge(ctx, turnsvc.AcknowledgeCommand{Handle: in.GetHandleId(), ResultID: in.GetResultId()}); err != nil {
		return nil, err
	}
	return &chatv1.TurnResultAcknowledged{}, nil
}
