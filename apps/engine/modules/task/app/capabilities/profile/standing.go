package profile

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Capability) Standing(ctx context.Context, scope task.CurrentBinding) (live bool) {
	c.d.Gate.Lock()
	record := c.tasks[scope.TaskID]
	var route capabilityport.SelectedJournal
	if record != nil {
		route = record.turns[scope].route
	}
	c.d.Gate.Unlock()
	if route == nil {
		return false
	}
	err := route.WithCurrent(ctx, func(current *task.CurrentBinding) error {
		live = current != nil && *current == scope
		return nil
	})
	return live && err == nil
}
