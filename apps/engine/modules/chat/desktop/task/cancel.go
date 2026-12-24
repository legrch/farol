package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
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
		return done(cancelled(answer))
	})
}

func cancelled(answer *service.CancelResult) wire.ChatTaskCancelled {
	out := wire.ChatTaskCancelled{Removed: answer.Removed}
	if answer.Discard != nil {
		status, code := failed(answer.Discard)
		out.Discard, out.Code = &status, &code
	}
	return out
}

// failed tells one step's failure as a call's own would be: whether it may have
// written, and its code.
func failed(why error) (status, code string) {
	refused, err := refusal(why)
	switch {
	case err != nil:
		return "unknown", ledgerFailed
	case refused.Status == "unknown":
		return "unknown", refused.Code
	}
	return "refused", refused.Code
}
