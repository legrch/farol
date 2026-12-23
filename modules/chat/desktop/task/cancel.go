package task

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/chat/app/services/task"
	"github.com/legrch/farol/transport/desktop"
)

// ledgerFailed is what is said of a failure that names no code of its own.
const ledgerFailed = "CHATGPT_TASK_JOURNAL_FAILED"

// cancel is chat.task.cancel.
func cancel(owner *service.Service) desktop.Method {
	return effect("ChatTaskCancel", func(ctx context.Context, body wire.ChatTaskCancel) (*desktop.Outcome, error) {
		answer, err := owner.Cancel(ctx, service.CancelCommand{ID: body.OperationId, KeepRecord: body.KeepRecord})
		if err != nil {
			return refusal(err)
		}
		cancelled := wire.ChatTaskCancelled{Removed: answer.Removed}
		if answer.Discard != nil {
			// The record's failure is told as a call's own would be.
			failed, err := refusal(answer.Discard)
			status, code := "unknown", ledgerFailed
			if err == nil {
				code = failed.Code
				if failed.Status != "unknown" {
					status = "refused"
				}
			}
			cancelled.Discard, cancelled.Code = &status, &code
		}
		return done(cancelled)
	})
}
