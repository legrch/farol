package profile

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// authority withdraws a turn's delegated authority with its lifetime and joins
// the grant to the caller of that turn's operation. A read names no operation;
// whoever asks for it checks the caller around it.
type authority struct {
	profile   *Capability
	grant     *capabilityport.HandoffGrant
	taskID    string
	operation string
}

var _ peerport.Authority = authority{}

// asking is the authority of one turn under a grant, for an operation or for a
// read.
func (c *Capability) asking(grant *capabilityport.HandoffGrant, taskID, operation string) authority {
	return authority{
		profile:   c,
		grant:     grant,
		taskID:    taskID,
		operation: operation,
	}
}

// unsent says the operation is the one the task is running and nothing of it has
// passed the write boundary yet.
func (c *Capability) unsent(taskID, operation string) bool {
	c.d.Gate.Lock()
	defer c.d.Gate.Unlock()
	record := c.tasks[taskID]
	return operation != "" && record != nil && record.served != nil && record.served.operation == operation && !record.served.sent.Load()
}

// asked asks the caller of an operation. One that is no longer claimed has
// nobody to ask, and is refused.
func (c *Capability) asked(ctx context.Context, operation string) error {
	if operation == "" {
		return nil
	}
	c.d.Gate.Lock()
	caller := c.callers[operation]
	c.d.Gate.Unlock()
	if caller == nil {
		return domain.ErrUnavailable
	}
	return caller(ctx)
}

func (a authority) Resolve(ctx context.Context, s task.Selection) (task.Binding, error) {
	if err := a.profile.available(ctx); err != nil {
		return task.Binding{}, err
	}
	b, err := a.grant.Authority.Resolve(ctx, s)
	if err != nil {
		return task.Binding{}, err
	}
	if err = a.profile.available(ctx); err != nil {
		return task.Binding{}, err
	}
	return b, nil
}

// Recheck asks the caller too while the operation has a write to come. What was
// sent is recorded whether or not the caller may still send: a known start must
// stay known, and every further write asks the caller again. The turn it started
// reports events long after, and they need only the grant: there is nobody left
// to ask, and the write boundary refuses an operation that ended.
func (a authority) Recheck(ctx context.Context, binding task.Binding) error {
	if err := a.profile.available(ctx); err != nil {
		return err
	}
	if current := a.grant.Selection.Binding(); a.operation == "" && current.Same(binding) {
		binding = current // A read of a task from before the volume was renumbered.
	}
	if err := a.grant.Authority.Recheck(ctx, binding); err != nil {
		return err
	}
	if a.profile.unsent(a.taskID, a.operation) {
		if err := a.profile.asked(ctx, a.operation); err != nil {
			return err
		}
	}
	return a.profile.available(ctx)
}

// caller asks the caller of the operation.
func (a authority) caller(ctx context.Context) error {
	if err := a.profile.available(ctx); err != nil {
		return err
	}
	if err := a.profile.asked(ctx, a.operation); err != nil {
		return err
	}
	return a.profile.available(ctx)
}
