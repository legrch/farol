package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Apply runs a change on the turn the caller named, or answers a stored one with
// its receipt. A task of Codex is never resumed.
func (t *turn) Apply(ctx context.Context, e capabilityport.HandoffEffect) (none task.Receipt, err error) {
	switch e.Action {
	case task.Create:
		return t.create(ctx, e)
	case task.Continue, task.Message, task.Cancel:
		return t.control(ctx, e)
	}
	return none, domain.ErrUnsupported
}

func validRequest(req capabilityport.HandoffEffect) bool {
	return task.ID(req.OperationID) && task.ID(req.TaskID) && ((req.Action == task.Cancel && req.Message == "") || (req.Action != task.Cancel && task.Text(req.Message, 32768)))
}
