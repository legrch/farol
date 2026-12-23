package task

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/chat/app/services/task"
	"github.com/legrch/farol/modules/chat/domain/operation"
	"github.com/legrch/farol/transport/desktop"
)

// current is chat.task.current, a read: it gives nothing up.
func current(owner *service.Service) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body wire.ChatTaskCurrent
		if !desktop.DecodeRead(r, "ChatTaskCurrent", &body) {
			return desktop.InvalidRequest()
		}
		answer, err := owner.Current(ctx, service.CurrentQuery{
			Kind: operation.Kind(body.Kind), Workspace: value(body.WorkspaceId),
			ID: value(body.OperationId), Shown: value(body.ShownId), Facts: taken(body.Facts),
		})
		if err != nil {
			return refusal(err)
		}
		return done(wire.ChatTaskVerdict{
			Refusal: optional(answer.Refusal), Code: optional(answer.Verdict.Code),
			Drop: answer.Verdict.Drop, Stands: answer.Verdict.Stands, Confirmable: answer.Verdict.Confirmable,
		})
	}}
}
