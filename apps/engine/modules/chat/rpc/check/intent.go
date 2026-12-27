package check

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var intending = invocation.Call[wire.ChatCheckIntent, *chatv1.CheckIntended]{
	Request: "ChatCheckIntent", Response: "ChatCheckIntended", Ended: left[wire.ChatCheckIntent],
	Result: func(out *chatv1.CheckIntended) (any, error) {
		return wire.ChatCheckIntended{Granted: out.GetGranted()}, nil
	},
}

// Intent is the call the Send of a check waits for.
func (s *Server) Intent(ctx context.Context, in *chatv1.CheckIntent) (*chatv1.CheckIntended, error) {
	answer, err := s.checks.Intent(ctx, service.IntentCommand{ID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	return &chatv1.CheckIntended{Granted: answer.Granted}, nil
}
