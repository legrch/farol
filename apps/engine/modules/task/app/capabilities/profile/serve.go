package profile

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// serve finds or makes the record and the route of a turn. A task keeps its one
// owner for the lifetime. The caller holds the gate.
func (c *Capability) serve(in capabilityport.HandoffScope) (record *owned, fresh bool, err error) {
	if c.d.Closed.Load() {
		return nil, false, domain.ErrUnavailable
	}
	b := in.Turn
	if record = c.tasks[b.TaskID]; record != nil {
		if record.selection.Binding() != in.Grant.Selection.Binding() {
			return nil, false, domain.ErrIdentity
		}
	} else {
		if len(c.tasks) >= maxTasks {
			return nil, false, domain.ErrUnavailable
		}
		owner, err := c.d.Journal.Owner(b.TaskID)
		if err != nil {
			return nil, false, err
		}
		record, fresh = &owned{
			owner:     owner,
			selection: in.Grant.Selection,
			turns:     make(map[task.CurrentBinding]turn),
			served:    &served{},
		}, true
	}
	if _, exists := record.turns[b]; !exists {
		if len(c.routes) >= maxRoutes {
			return nil, false, domain.ErrUnavailable
		}
		route, err := record.owner.Select(b)
		if err != nil {
			return nil, false, err
		}
		record.turns[b] = turn{route: route}
		c.routes = append(c.routes, route)
	}
	c.tasks[b.TaskID] = record
	return record, fresh, nil
}
