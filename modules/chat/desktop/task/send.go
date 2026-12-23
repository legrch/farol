package task

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/chat/app/services/task"
	"github.com/legrch/farol/transport/desktop"
)

// submit is chat.task.submit, the call a Send of attachments waits for.
func submit(owner *service.Service) desktop.Method {
	return effect("ChatTaskSubmit", func(ctx context.Context, body wire.ChatTaskSubmit) (*desktop.Outcome, error) {
		answer, err := owner.Submit(ctx, service.SubmitCommand{ID: body.OperationId, Facts: taken(body.Facts)})
		if err != nil {
			return refusal(err)
		}
		return done(wire.ChatTaskSubmitted{
			Granted: answer.Granted, Code: optional(answer.Verdict.Code), Drop: answer.Verdict.Drop,
		})
	})
}
