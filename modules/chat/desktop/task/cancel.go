package task

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/chat/app/services/task"
	"github.com/legrch/farol/transport/desktop"
)

// cancel is chat.task.cancel.
func cancel(owner *service.Service) desktop.Method {
	return effect("ChatTaskCancel", func(ctx context.Context, body wire.ChatTaskCancel) (*desktop.Outcome, error) {
		answer, err := owner.Cancel(ctx, service.CancelCommand{ID: body.OperationId, KeepRecord: body.KeepRecord})
		if err != nil {
			return refusal(err)
		}
		return done(wire.ChatTaskCancelled{Removed: answer.Removed})
	})
}
