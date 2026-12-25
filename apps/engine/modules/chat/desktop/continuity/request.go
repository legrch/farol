package continuity

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func decimal(value int64) string { return strconv.FormatInt(value, 10) }

func (a *Adapter) restore(body wire.ChatSessionRestore) job {
	cmd := app.RestoreCommand{Loaded: body.Loaded, ModelID: body.Model}
	for _, task := range body.Tasks {
		cmd.Tasks = append(cmd.Tasks, task.Task)
	}
	return func(ctx context.Context, owner Contexts) (wire.ChatSessionDone, error) {
		result, err := owner.Restore(ctx, cmd)
		if err != nil {
			return wire.ChatSessionDone{}, err
		}
		fence := result.Fence
		out := wire.ChatSessionRestored{Status: string(fence.Status), Code: optional(fence.Code),
			Unresolved: uint32(fence.Unresolved), Held: fence.Held,
			Views: []wire.ChatSessionView{}, Swept: []wire.ChatSessionTask{}}
		for _, shown := range result.Views {
			out.Views = append(out.Views, view(shown.TaskID, shown.View))
		}
		// The list only tells; one too long for its frame is cut.
		for _, task := range result.Swept[:min(len(result.Swept), 1024)] {
			out.Swept = append(out.Swept, wire.ChatSessionTask{Task: task})
		}
		return wire.ChatSessionDone{Restored: &out}, nil
	}
}

func (a *Adapter) remove(body wire.ChatSessionDelete) job {
	return func(ctx context.Context, owner Contexts) (wire.ChatSessionDone, error) {
		_, err := owner.Delete(ctx, app.DeleteCommand{TaskID: body.Task, ModelID: body.Model})
		status := "done"
		switch {
		case err != nil && failure.Of(err) == failure.Unknown:
			status = "unknown"
		case err != nil:
			status = "refused"
		}
		return wire.ChatSessionDone{Deleted: &wire.ChatSessionDeleted{Status: status}}, nil
	}
}
