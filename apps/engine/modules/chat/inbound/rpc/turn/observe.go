package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.ChatAction, *chatv1.TurnObserved]{
	Request: "ChatAction", Response: "Empty", Ended: ended[wire.ChatAction],
}

// Observe takes the next step of one turn: its Send, or one look at its page. A
// deadline that the browser exchange cannot honor refuses only the look: a request
// that came late still sends its queued turn.
func (s *Server) Observe(ctx context.Context, in *chatv1.TurnObserve) (*chatv1.TurnObserved, error) {
	deadline := in.GetDeadlineMillis()
	if _, err := exchange.Deadline(deadline); err != nil {
		deadline = 0
	}
	if _, err := s.turns.Observe(ctx, turnsvc.ObserveCommand{Handle: in.GetHandleId(), DeadlineMillis: deadline}); err != nil {
		return nil, err
	}
	return &chatv1.TurnObserved{}, nil
}
