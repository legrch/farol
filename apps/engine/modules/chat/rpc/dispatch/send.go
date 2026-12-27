package dispatch

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var sending = invocation.Call[wire.ChatDispatch, *chatv1.Dispatched]{
	Request: "ChatDispatch", Response: "ChatDispatched",
	Ended:  func(*wire.ChatDispatch) error { return context.Canceled },
	Result: func(out *chatv1.Dispatched) (any, error) { return wire.ChatDispatched{Sent: out.GetSent()}, nil },
}

// Send gives the turn a page and sends it.
func (s *Server) Send(ctx context.Context, in *chatv1.Dispatch) (*chatv1.Dispatched, error) {
	out, err := s.turns.Send(ctx, service.SendCommand{Handle: in.GetHandleId()})
	if err != nil {
		return nil, err
	}
	return &chatv1.Dispatched{Sent: out.Sent}, nil
}
