package task

import (
	"context"

	tasksvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/invocation"
)

var preparing = invocation.Call[wire.ChatTaskPrepare, *chatv1.TaskPrepared]{
	Response: "ChatTaskPrepared",
	Ended:    left[wire.ChatTaskPrepare],
}

// Prepare is the one call that takes the selected paths. It runs beside the
// other methods, so that none of them waits for a disk.
func (s *Server) Prepare(ctx context.Context, in *chatv1.TaskPrepare) (*chatv1.TaskPrepared, error) {
	command := tasksvc.PrepareTaskCommand{
		ID:        in.GetOperationId(),
		Kind:      operation.Kind(in.GetKind()),
		Workspace: in.GetWorkspaceId(),
		Shown:     in.GetShownId(),
		Facts:     facts(in.GetFacts()),
	}
	for _, selected := range in.GetPaths() {
		command.Paths = append(command.Paths, selected.GetPath())
	}
	answer, err := s.tasks.PrepareTask(ctx, command)
	if err != nil {
		return nil, err
	}
	expires, _ := clock.Stamp(answer.Until)
	return &chatv1.TaskPrepared{
		ExpiresAt: expires,
		Files:     files(answer.Files),
	}, nil
}
