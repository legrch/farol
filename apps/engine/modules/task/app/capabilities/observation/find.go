package observation

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Find reads a visible task. A hidden one answers as one that never was.
func (c *Capability) Find(ctx context.Context, input capabilityport.FindParams) (*repoport.Snapshot, error) {
	grant, taskID := input.Grant, input.TaskID

	if !task.ID(taskID) {
		return nil, domain.ErrInvalid
	}
	found, err := c.d.Journal.FindTask(ctx, taskID)
	if err != nil {
		return nil, domain.ErrUnknown
	}
	if found == nil || !c.visible(grant, found.Task.Binding(), found.Task.Parent(), found.Task.Admission().Binding) {
		return nil, task.Absent(c.d.Journal.Fenced())
	}
	return found, nil
}
