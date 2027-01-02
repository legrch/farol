package task

import (
	"context"

	tasksvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ChatTaskCurrent, *chat.TaskVerdict]{
	Response: "ChatTaskVerdict",
	Ended:    left[wire.ChatTaskCurrent],
}

// Current is a read: it gives nothing up.
func (s *Server) Current(ctx context.Context, in *chat.TaskCurrent) (*chat.TaskVerdict, error) {
	answer, err := s.tasks.ReadTask(ctx, tasksvc.ReadTaskQuery{
		Kind:      operation.Kind(in.GetKind()),
		Workspace: in.GetWorkspaceId(),
		ID:        in.GetOperationId(),
		Shown:     in.GetShownId(),
		Facts:     facts(in.GetFacts()),
	})
	if err != nil {
		return nil, err
	}
	return &chat.TaskVerdict{
		Refusal:     optional(answer.Refusal),
		Code:        optional(answer.Verdict.Code),
		Drop:        answer.Verdict.Drop,
		Stands:      answer.Verdict.Stands,
		Confirmable: answer.Verdict.Confirmable,
	}, nil
}
