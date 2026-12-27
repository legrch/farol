package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.ChatTaskCurrent, *chatv1.TaskVerdict]{
	Request: "ChatTaskCurrent", Response: "ChatTaskVerdict", Ended: left[wire.ChatTaskCurrent],
	Result: func(out *chatv1.TaskVerdict) (any, error) {
		return wire.ChatTaskVerdict{
			Refusal: out.Refusal, Code: out.Code,
			Drop: out.GetDrop(), Stands: out.GetStands(), Confirmable: out.GetConfirmable(),
		}, nil
	},
}

// Current is a read: it gives nothing up.
func (s *Server) Current(ctx context.Context, in *chatv1.TaskCurrent) (*chatv1.TaskVerdict, error) {
	answer, err := s.tasks.Current(ctx, service.CurrentQuery{
		Kind: operation.Kind(in.GetKind()), Workspace: in.GetWorkspaceId(),
		ID: in.GetOperationId(), Shown: in.GetShownId(), Facts: facts(in.GetFacts()),
	})
	if err != nil {
		return nil, err
	}
	return &chatv1.TaskVerdict{
		Refusal: optional(answer.Refusal), Code: optional(answer.Verdict.Code),
		Drop: answer.Verdict.Drop, Stands: answer.Verdict.Stands, Confirmable: answer.Verdict.Confirmable,
	}, nil
}
