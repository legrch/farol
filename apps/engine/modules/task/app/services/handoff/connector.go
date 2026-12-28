package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Connector are the operations as the participant of one connector slot asks for
// them. The lease and the publication of the slot are asked before each operation,
// by it, and again before anything is told. Whoever asks names no Caller: the call
// is its own.
type Connector struct {
	run  *Run
	slot capability.HandoffSlot
}

// Over is nil without the right to see, and over a slot that lacks a part.
func (r *Run) Over(slot capability.HandoffSlot) *Connector {
	if r == nil || !r.rights.See || slot.Read == nil || slot.Write == nil || slot.Published == nil || slot.Stopped == nil {
		return nil
	}
	return &Connector{run: r, slot: slot}
}

// Sees says that the reads are served: catalogue, list, status, result and
// operation.
func (c *Connector) Sees() bool { return c != nil }

// Controls says that the changes are served as well: create, message, continue and
// stop.
func (c *Connector) Controls() bool { return c != nil && c.run.rights.Control }

func (c *Connector) Catalogue(ctx context.Context, q CatalogueQuery) (*CatalogueResult, error) {
	return seen(ctx, c, func(ctx context.Context, tasks tasks, caller capability.HandoffCaller) (*CatalogueResult, error) {
		q.Caller = caller
		return tasks.Catalogue(ctx, q)
	})
}

func (c *Connector) List(ctx context.Context, q ListQuery) (*ListResult, error) {
	return seen(ctx, c, func(ctx context.Context, tasks tasks, caller capability.HandoffCaller) (*ListResult, error) {
		q.Caller = caller
		return tasks.List(ctx, q)
	})
}

func (c *Connector) Status(ctx context.Context, q StatusQuery) (*StatusResult, error) {
	return seen(ctx, c, func(ctx context.Context, tasks tasks, caller capability.HandoffCaller) (*StatusResult, error) {
		q.Caller = caller
		return tasks.Status(ctx, q)
	})
}

func (c *Connector) Result(ctx context.Context, q ResultQuery) (*ResultResult, error) {
	return seen(ctx, c, func(ctx context.Context, tasks tasks, caller capability.HandoffCaller) (*ResultResult, error) {
		q.Caller = caller
		return tasks.Result(ctx, q)
	})
}

func (c *Connector) Operation(ctx context.Context, q OperationQuery) (*OperationResult, error) {
	return seen(ctx, c, func(ctx context.Context, tasks tasks, caller capability.HandoffCaller) (*OperationResult, error) {
		q.Caller = caller
		return tasks.Operation(ctx, q)
	})
}

func (c *Connector) Create(ctx context.Context, d CreateCommand) (*CreateResult, error) {
	return changed(ctx, c, d.DeadlineMillis, true, func(ctx context.Context, tasks tasks, caller capability.HandoffCaller) (*CreateResult, error) {
		d.Caller = caller
		return tasks.Create(ctx, d)
	})
}

func (c *Connector) Message(ctx context.Context, d MessageCommand) (*MessageResult, error) {
	return changed(ctx, c, d.DeadlineMillis, true, func(ctx context.Context, tasks tasks, caller capability.HandoffCaller) (*MessageResult, error) {
		d.Caller = caller
		return tasks.Message(ctx, d)
	})
}

func (c *Connector) Continue(ctx context.Context, d ContinueCommand) (*ContinueResult, error) {
	return changed(ctx, c, d.DeadlineMillis, true, func(ctx context.Context, tasks tasks, caller capability.HandoffCaller) (*ContinueResult, error) {
		d.Caller = caller
		return tasks.Continue(ctx, d)
	})
}

// Stop ends work, so it may still be sent while the run retires.
func (c *Connector) Stop(ctx context.Context, d StopCommand) (*StopResult, error) {
	return changed(ctx, c, d.DeadlineMillis, false, func(ctx context.Context, tasks tasks, caller capability.HandoffCaller) (*StopResult, error) {
		d.Caller = caller
		return tasks.Stop(ctx, d)
	})
}

// operation asks one operation of the lifetime for a caller.
type operation[Out any] func(context.Context, tasks, capability.HandoffCaller) (*Out, error)

// seen admits one read.
func seen[Out any](ctx context.Context, c *Connector, ask operation[Out]) (*Out, error) {
	if !c.run.enter(false, false) {
		return nil, task.ErrUnavailable
	}
	defer c.run.leave(false)
	// A read leaves nothing to settle, so an owner's Stop ends all of it.
	reading, cancel := c.run.budget.Execution(ctx)
	defer cancel()
	return leased(reading, c, c.slot.Read, false, false, ask)
}

// changed admits one change. starts says that it asks for work: once the end of the
// run began, no such change is sent.
func changed[Out any](ctx context.Context, c *Connector, millis string, starts bool, ask operation[Out]) (*Out, error) {
	if !c.run.enter(true, false) {
		return nil, task.ErrUnavailable
	}
	defer c.run.leave(true)
	ctx, cancel, err := c.run.bounded(ctx, millis)
	if err != nil {
		return nil, err
	}
	defer cancel()
	// Reading the grant may make the scratch folder, which only a publication that
	// still names a task may cause.
	if c.slot.Published(ctx) != nil {
		return nil, task.ErrUnavailable
	}
	lease := c.slot.Read
	if c.run.writes(ctx) {
		lease = c.slot.Write
	}
	return leased(ctx, c, lease, true, starts, ask)
}

// leased runs one admitted call under a lease of its slot.
func leased[Out any](ctx context.Context, c *Connector, lease capability.HandoffLease, effect, starts bool, ask operation[Out]) (*Out, error) {
	deadline, current, err := lease(ctx)
	if err != nil {
		return nil, task.ErrUnavailable
	}
	// A Stop of the connector ends what is sent for it at once: the grant may still
	// stand while the owner's change waits for this call to return.
	stopped := c.slot.Stopped(ctx)
	// Codex gets less than the lease, so that what it did can still be told.
	bounded, release := c.run.within(c.run.budget.Until(ctx, deadline), deadline)
	defer release()
	granted := func(ctx context.Context) error {
		if current(ctx) != nil || c.slot.Published(ctx) != nil {
			return task.ErrUnavailable
		}
		return nil
	}
	// The end of the run does so too, and it comes before that of the connector: a
	// change that still waits starts no work after it.
	over := func(ctx context.Context) bool { return stopped(ctx) || starts && c.run.retiring() }
	caller := func(ctx context.Context) error {
		if over(ctx) {
			return task.ErrUnavailable
		}
		if err := granted(ctx); err != nil {
			return err
		}
		// The lease and the publication may have waited for a lock, and either end may
		// have begun meanwhile.
		if over(ctx) {
			return task.ErrUnavailable
		}
		return nil
	}
	if caller(bounded) != nil {
		return nil, task.ErrUnavailable
	}
	tasks, err := c.run.tasks()
	if err := failed(err, tasks == nil); err != nil {
		return nil, err
	}
	out, err := ask(bounded, tasks, caller)
	// A Stop alone withholds nothing here. The operation answered under it: a
	// change it did not store as unavailable, a stored one as unknown.
	if granted(bounded) != nil {
		return nil, withheld(effect, err)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// writes is true unless the grant of the moment is known not to write.
func (r *Run) writes(ctx context.Context) bool {
	grant, err := r.grants.Current(ctx)
	return err != nil || grant == nil || grant.Sandbox != "read-only"
}

// withheld tells nothing of an answer whose caller may no longer have it. A
// change that ran may be stored, by this call or by the one it repeats, whatever
// it answered: it never reads as one that was not.
func withheld(effect bool, err error) error {
	switch {
	case errors.Is(err, capability.ErrHandoffHeld):
		return capability.ErrHandoffHeld
	case effect, errors.Is(err, task.ErrUnknown):
		return task.ErrUnknown
	default:
		return task.ErrUnavailable
	}
}
