package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// prepare is chat.task.prepare: the one call that takes the selected paths. It
// runs beside the other methods, so that none of them waits for a disk.
func prepare(owner *service.Service) desktop.Method {
	method := effect("ChatTaskPrepare", func(ctx context.Context, body wire.ChatTaskPrepare) (*desktop.Outcome, error) {
		command := service.PrepareCommand{
			ID: body.OperationId, Kind: operation.Kind(body.Kind),
			Workspace: value(body.WorkspaceId), Shown: value(body.ShownId), Facts: Facts(body.Facts),
		}
		if body.Paths != nil {
			for _, selected := range *body.Paths {
				command.Paths = append(command.Paths, selected.Path)
			}
		}
		answer, err := owner.Prepare(ctx, command)
		if err != nil {
			return refusal(err)
		}
		expires, _ := clock.Stamp(answer.Until)
		return done(wire.ChatTaskPrepared{ExpiresAt: expires, Files: files(answer.Files)})
	})
	method.Concurrent = true
	return method
}
