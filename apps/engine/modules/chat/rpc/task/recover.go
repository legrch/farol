package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var recovery = invocation.Call[wire.ChatTaskRecover, *chatv1.TaskRecovered]{
	Request: "ChatTaskRecover", Response: "ChatTaskRecovered", Ended: left[wire.ChatTaskRecover],
	Result: func(*chatv1.TaskRecovered) (any, error) { return wire.ChatTaskRecovered{}, nil },
}

// Recover is asked once at the start of the app.
func (s *Server) Recover(ctx context.Context, _ *chatv1.TaskRecover) (*chatv1.TaskRecovered, error) {
	if _, err := s.tasks.Recover(ctx, service.RecoverCommand{}); err != nil {
		return nil, err
	}
	return &chatv1.TaskRecovered{}, nil
}
