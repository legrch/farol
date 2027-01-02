package task

import (
	"context"

	tasksvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var cancelling = invocation.Call[wire.ChatTaskCancel, *chat.TaskCancelled]{
	Response: "ChatTaskCancelled",
	Ended:    left[wire.ChatTaskCancel],
}

// Cancel gives a preview up.
func (s *Server) Cancel(ctx context.Context, in *chat.TaskCancel) (*chat.TaskCancelled, error) {
	answer, err := s.tasks.CancelTask(ctx, tasksvc.CancelTaskCommand{
		ID:         in.GetOperationId(),
		KeepRecord: in.GetKeepRecord(),
	})
	if err != nil {
		return nil, err
	}
	return cancelled(answer), nil
}

func cancelled(answer *tasksvc.CancelTaskResult) *chat.TaskCancelled {
	out := &chat.TaskCancelled{Removed: answer.Removed}
	if answer.Discard != nil {
		status, code := failed(answer.Discard)
		out.Discard, out.Code = &status, &code
	}
	return out
}
