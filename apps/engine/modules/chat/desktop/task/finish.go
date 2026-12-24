package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// finish is chat.task.finish: how the page of a granted Send ended. Each of the
// three things it keeps has its own answer.
func finish(owner *service.Service, mapping Mapping) desktop.Method {
	return effect("ChatTaskFinish", func(ctx context.Context, body wire.ChatTaskFinish) (*desktop.Outcome, error) {
		// A count too large for int64 becomes negative, which no record holds.
		command := service.FinishCommand{ID: body.OperationId, State: operation.State(body.State), Code: value(body.Code),
			Deltas: int64(desktop.Uint(body.DeltaCount)), Characters: int64(desktop.Uint(body.ObservedCharacters))}
		if page := body.Page; page != nil {
			command.Page = &client.Shown{Routed: page.Routed, Address: page.Address}
		}
		answer, err := owner.Finish(ctx, command)
		if err != nil {
			return refusal(err)
		}
		out := wire.ChatTaskFinished{Removed: answer.Removed}
		if answer.Saved != nil {
			saved := mapping.Saved(*answer.Saved)
			out.Saved = &saved
		}
		if answer.SavedErr != nil {
			status, _ := failed(answer.SavedErr)
			out.SavedFailure = &status
		}
		if answer.RecordErr != nil {
			status, _ := failed(answer.RecordErr)
			out.RecordFailure = &status
			return done(out)
		}
		record := mapping.Record(answer.Record)
		out.Record = &record
		return done(out)
	})
}
