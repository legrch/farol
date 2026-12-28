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

// Observe reads the page of one turn once. A deadline that the browser exchange
// cannot honor is refused before the owner is asked.
func (s *Server) Observe(ctx context.Context, in *chatv1.TurnObserve) (*chatv1.TurnObserved, error) {
	deadline := in.GetDeadlineMillis()
	if _, err := exchange.Deadline(deadline); err != nil {
		return nil, errRequest
	}
	if _, err := s.turns.Observe(ctx, turnsvc.ObserveCommand{Handle: in.GetHandleId(), DeadlineMillis: deadline}); err != nil {
		return nil, err
	}
	return &chatv1.TurnObserved{}, nil
}
