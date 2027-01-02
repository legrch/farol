package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var acknowledging = invocation.Call[wire.ChatResultAck, *chat.TurnResultAcknowledged]{
	Response: "Empty",
}

// AcknowledgeResult says that the result of a turn was delivered.
func (s *Server) AcknowledgeResult(ctx context.Context, in *chat.TurnResultAck) (*chat.TurnResultAcknowledged, error) {
	if err := s.turns.AcknowledgeTurn(ctx, turnsvc.AcknowledgeTurnCommand{
		Handle:   in.GetHandleId(),
		ResultID: in.GetResultId(),
	}); err != nil {
		return nil, err
	}
	return &chat.TurnResultAcknowledged{}, nil
}
