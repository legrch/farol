package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/invocation"
)

var preparing = invocation.Call[wire.ChatTaskPrepare, *chatv1.TaskPrepared]{
	Request: "ChatTaskPrepare", Response: "ChatTaskPrepared", Ended: left[wire.ChatTaskPrepare],
	Result: func(out *chatv1.TaskPrepared) (any, error) {
		return wire.ChatTaskPrepared{ExpiresAt: out.GetExpiresAt(), Files: shownFiles(out.GetFiles())}, nil
	},
}

// Prepare is the one call that takes the selected paths. It runs beside the
// other methods, so that none of them waits for a disk.
func (s *Server) Prepare(ctx context.Context, in *chatv1.TaskPrepare) (*chatv1.TaskPrepared, error) {
	command := service.PrepareCommand{
		ID: in.GetOperationId(), Kind: operation.Kind(in.GetKind()),
		Workspace: in.GetWorkspaceId(), Shown: in.GetShownId(), Facts: facts(in.GetFacts()),
	}
	for _, selected := range in.GetPaths() {
		command.Paths = append(command.Paths, selected.GetPath())
	}
	answer, err := s.tasks.Prepare(ctx, command)
	if err != nil {
		return nil, err
	}
	expires, _ := clock.Stamp(answer.Until)
	return &chatv1.TaskPrepared{ExpiresAt: expires, Files: files(answer.Files)}, nil
}
