package task

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/chat/app/services/task"
	"github.com/legrch/farol/transport/desktop"
)

// recovery is chat.task.recover, asked once at the start of the app.
func recovery(owner *service.Service) desktop.Method {
	return effect("ChatTaskRecover", func(ctx context.Context, _ wire.ChatTaskRecover) (*desktop.Outcome, error) {
		if _, err := owner.Recover(ctx, service.RecoverCommand{}); err != nil {
			return refusal(err)
		}
		return done(wire.ChatTaskRecovered{})
	})
}
