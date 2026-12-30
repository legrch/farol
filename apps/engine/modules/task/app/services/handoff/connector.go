package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Connector are the operations as the participant of one connector slot asks for
// them. The lease and the publication of the slot are asked before each operation,
// by it, and again before anything is told. Whoever asks names no caller: the call
// is its own.
type Connector struct {
	run  *Run
	slot capability.HandoffSlot
}

// Over is nil without the right to see, and over a slot that lacks a part.
func (r *Run) Over(slot capability.HandoffSlot) *Connector {
	if r == nil || !r.rights.See || slot.Project == nil || slot.Read == nil || slot.Write == nil || slot.Published == nil || slot.Stopped == nil {
		return nil
	}
	return &Connector{run: r, slot: slot}
}

// Sees says that the reads are served: catalogue, list, status, result and
// operation.
func (c *Connector) Sees() bool { return c != nil }

// Creates selects the start method independently of later controls.
func (c *Connector) Creates() bool { return c != nil && (c.run.rights.Create || c.run.rights.Control) }

// Controls selects message, continue and stop as well.
func (c *Connector) Controls() bool { return c != nil && c.run.rights.Control }

// operation asks one operation of the lifetime, bound to its caller.
type operation[Out any] func(context.Context, calls) (*Out, error)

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

// changed admits only methods this launch serves. Only a stop may still be
// sent once retirement has begun.
func changed[Out any](ctx context.Context, c *Connector, millis string, action task.Action, ask operation[Out]) (*Out, error) {
	if !c.Controls() && !(action == task.Create && c.Creates()) {
		return nil, task.ErrUnsupported
	}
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
	if c.run.writes(ctx) {
		return leased(ctx, c, c.slot.Write, true, action != task.Cancel, ask)
	}
	// The publication may change while we take the lease. A read lease
	// can never carry a later workspace-write selection.
	reader := *c
	reader.slot.Project = func(ctx context.Context, project publication.AgentProject) (bool, error) {
		if project.Sandbox != codexdomain.ReadOnly {
			return false, task.ErrUnavailable
		}
		return c.slot.Project(ctx, project)
	}
	return leased(ctx, &reader, reader.slot.Read, true, action != task.Cancel, ask)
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
	out, err := ask(bounded, tasks(caller, c.slot.Project))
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
