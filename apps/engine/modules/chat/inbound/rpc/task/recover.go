package task

import (
	"context"

	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var recovery = invocation.Call[wire.ChatTaskRecover, *chat.TaskRecovered]{
	Response: "ChatTaskRecovered",
	Ended:    left[wire.ChatTaskRecover],
}

// Recover is asked once at the start of the app.
func (s *Server) Recover(ctx context.Context, _ *chat.TaskRecover) (*chat.TaskRecovered, error) {
	if err := s.tasks.RecoverTask(ctx); err != nil {
		return nil, err
	}
	return &chat.TaskRecovered{}, nil
}
