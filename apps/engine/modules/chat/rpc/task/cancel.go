package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var cancelling = invocation.Call[wire.ChatTaskCancel, *chatv1.TaskCancelled]{
	Request: "ChatTaskCancel", Response: "ChatTaskCancelled", Ended: left[wire.ChatTaskCancel],
	Result: func(out *chatv1.TaskCancelled) (any, error) { return shownCancelled(out), nil },
}

// Cancel gives a preview up.
func (s *Server) Cancel(ctx context.Context, in *chatv1.TaskCancel) (*chatv1.TaskCancelled, error) {
	answer, err := s.tasks.Cancel(ctx, service.CancelCommand{ID: in.GetOperationId(), KeepRecord: in.GetKeepRecord()})
	if err != nil {
		return nil, err
	}
	return cancelled(answer), nil
}

func cancelled(answer *service.CancelResult) *chatv1.TaskCancelled {
	out := &chatv1.TaskCancelled{Removed: answer.Removed}
	if answer.Discard != nil {
		status, code := failed(answer.Discard)
		out.Discard, out.Code = &status, &code
	}
	return out
}

func shownCancelled(out *chatv1.TaskCancelled) wire.ChatTaskCancelled {
	return wire.ChatTaskCancelled{Removed: out.GetRemoved(), Discard: out.Discard, Code: out.Code}
}
