package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// submit is chat.task.submit, the call a Send of attachments waits for.
func submit(owner *service.Service) desktop.Method {
	return effect("ChatTaskSubmit", func(ctx context.Context, body wire.ChatTaskSubmit) (*desktop.Outcome, error) {
		answer, err := owner.Submit(ctx, service.SubmitCommand{ID: body.OperationId, Facts: Facts(body.Facts), Saved: body.Saved})
		if err != nil {
			return refusal(err)
		}
		out := wire.ChatTaskSubmitted{Granted: answer.Granted, Code: optional(answer.Verdict.Code)}
		if answer.Granted {
			out.Send = &wire.ChatTaskSend{Prompt: answer.Message, Files: files(answer.Files)}
		}
		if answer.Dropped != nil {
			dropped := cancelled(answer.Dropped)
			out.Dropped = &dropped
		}
		return done(out)
	})
}
