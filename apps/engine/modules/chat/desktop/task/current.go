package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// current is chat.task.current, a read: it gives nothing up.
func current(owner *service.Service) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.ChatTaskCurrent
		if !envelope.DecodeRead(r, "ChatTaskCurrent", &body) {
			return envelope.InvalidRequest()
		}
		answer, err := owner.Current(ctx, service.CurrentQuery{
			Kind: operation.Kind(body.Kind), Workspace: value(body.WorkspaceId),
			ID: value(body.OperationId), Shown: value(body.ShownId), Facts: Facts(body.Facts),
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
