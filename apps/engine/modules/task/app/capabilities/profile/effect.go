package profile

import (
	"context"
	"errors"
	"slices"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// enter begins the one effect a task may have in flight. That none is sent while
// the outcome of another is unknown is the journal's rule: it admits no second
// pending operation, in this run or a later one.
func (c *Capability) enter(in capabilityport.HandoffScope, operation string) (*owned, bool, error) {
	c.d.Gate.Lock()
	defer c.d.Gate.Unlock()
	if c.callers[operation] == nil {
		return nil, false, domain.ErrUnavailable
	}
	record, fresh, err := c.serve(in)
	if err != nil {
		return nil, false, err
	}
	if record.served.operation != "" {
		return nil, false, domain.ErrUnavailable
	}
	record.served.operation, record.served.sent = operation, c.d.Flags.NewFlag()
	selected := record.turns[in.Turn]
	selected.authority = c.asking(in.Grant, in.Turn.TaskID, operation)
	record.turns[in.Turn] = selected
	return record, fresh, nil
}

// epoch is the next one for a turn that is to start. An attempt that stored
// nothing may have closed its own, so none is used twice in a run.
func (c *Capability) epoch(b task.CurrentBinding) uint64 {
	c.d.Gate.Lock()
	defer c.d.Gate.Unlock()
	next := b.TaskEpoch
	if record := c.tasks[b.TaskID]; record != nil {
		next = max(next, record.served.spent+1)
		for used := range record.turns {
			next = max(next, used.TaskEpoch+1)
		}
	}
	return next
}

// effect runs over the task's own client, opened now unless it has one that the
// grant still covers. Reused says that it had.
func (c *Capability) effect(ctx context.Context, in capabilityport.HandoffScope, record *owned, effect capabilityport.HandoffEffect) (receipt task.Receipt, reused bool, err error) {
	c.retire(ctx, in, record)
	if effect.Action == task.Cancel && c.over(record, effect.Expected) {
		return task.Receipt{}, false, domain.ErrState
	}
	turn, reused, err := c.prepareEffect(ctx, in, record)
	if err != nil {
		return task.Receipt{}, reused, err
	}
	receipt, err = turn.Apply(ctx, effect)
	return receipt, reused, err
}

func (c *Capability) prepareEffect(ctx context.Context, in capabilityport.HandoffScope, record *owned) (capabilityport.HandoffTurn, bool, error) {
	c.d.Gate.Lock()
	defer c.d.Gate.Unlock()
	reused := record.served.active != nil
	selected := record.turns[in.Turn]
	turn, err := c.prepare(ctx, in, &record.served.active, selected.route, selected.authority, true)
	return turn, reused, err
}

// outcome tells what became of an effect, asking the journal unless the answer
// is already a known one.
func (c *Capability) outcome(ctx context.Context, operation string, receipt task.Receipt, err error) (task.Receipt, task.Kept, error) {
	if err == nil && receipt.State == task.Known {
		return receipt, task.Settled, nil
	}
	op, lookup := c.d.Journal.FindOperation(ctx, operation)
	var journaled *task.Journaled
	if op != nil {
		journaled = &task.Journaled{
			Receipt: op.Receipt,
			Settled: op.Settled,
		}
	}
	return task.Outcome(err, journaled, lookup, errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled))
}

// leave ends an effect. A turn that never began is forgotten, for its route
// serves nothing more. Its task goes with it only when that was never created:
// one the journal has may be read right now over a route of the same owner.
func (c *Capability) leave(record *owned, scope task.CurrentBinding, unbegun, uncreated bool) {
	c.d.Gate.Lock()
	defer c.d.Gate.Unlock()
	record.served.operation, record.served.sent = "", nil
	if !unbegun {
		return
	}
	route := record.turns[scope].route
	c.routes = slices.DeleteFunc(c.routes, func(r capabilityport.SelectedJournal) bool { return r == route })
	delete(record.turns, scope)
	record.served.spent = max(record.served.spent, scope.TaskEpoch)
	if uncreated {
		delete(c.tasks, scope.TaskID)
	}
}

// drop closes the client of a task once nothing is in flight over it.
func (c *Capability) drop(ctx context.Context, record *owned) {
	c.d.Gate.Lock()
	selected := record.served.active
	record.served.active = nil
	c.d.Gate.Unlock()
	if selected != nil {
		c.part(ctx, record, selected.c)
	}
}

// part closes a client its task has given up, and keeps what it was told of an end.
func (c *Capability) part(ctx context.Context, record *owned, attached clientport.ProfileClient) {
	_ = c.release(ctx, attached)
	if at := attached.Ended(); at != (task.Reference{}) {
		c.d.Gate.Lock()
		record.served.ended = at
		c.d.Gate.Unlock()
	}
}

// over says that a client of the task, this one or one before, was told that
// exactly this turn ended.
func (c *Capability) over(record *owned, turn task.Reference) bool {
	c.d.Gate.Lock()
	selected, before := record.served.active, record.served.ended
	c.d.Gate.Unlock()
	return turn != (task.Reference{}) && (before == turn || selected != nil && selected.c.Ended() == turn)
}

// retire closes, before an effect, this task's client when the grant was renewed
// since, and the idle ones of other tasks. A client with an effect in flight
// stays. One that does not close holds nothing back: only an effect in flight
// passes the write boundary.
func (c *Capability) retire(ctx context.Context, in capabilityport.HandoffScope, record *owned) {
	c.d.Gate.Lock()
	idle := map[*owned]clientport.ProfileClient{}
	for _, other := range c.tasks {
		if other.served.active == nil {
			continue
		}
		if other == record && !other.served.active.matches(in) || other != record && other.served.operation == "" {
			idle[other] = other.served.active.c
			other.served.active = nil
		}
	}
	c.d.Gate.Unlock()
	for other, attached := range idle {
		c.part(ctx, other, attached)
	}
}
