package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// recovery is chat.task.recover, asked once at the start of the app.
func recovery(owner *service.Service) envelope.Method {
	return effect("ChatTaskRecover", func(ctx context.Context, _ wire.ChatTaskRecover) (*envelope.Outcome, error) {
		if _, err := owner.Recover(ctx, service.RecoverCommand{}); err != nil {
			return refusal(err)
		}
		return done(wire.ChatTaskRecovered{})
	})
}
