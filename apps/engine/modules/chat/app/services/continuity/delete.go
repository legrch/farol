package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// DeleteCommand names a closed task.
type DeleteCommand struct{ TaskID, ModelID string }

// DeleteResult is empty.
type DeleteResult struct{}

// Delete removes the context of a closed task and then releases its fences: a
// task that is gone has no owner left to observe its summaries.
func (c *Continuity) Delete(ctx context.Context, cmd DeleteCommand) (*DeleteResult, error) {
	if !bounded(cmd.TaskID) {
		return nil, requestInvalid
	}
	end, err := c.turn(ctx, cmd.TaskID)
	if err != nil {
		return nil, err
	}
	defer end()
	binding := c.binding(cmd.TaskID, cmd.ModelID)
	c.closed(ctx, binding)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Once begun it is finished: one that stops part way leaves a lease.
	if err := c.deps.Tasks.DeleteTask(context.WithoutCancel(ctx), binding); err != nil {
		return nil, err
	}
	_ = c.deps.Fences.Release(context.WithoutCancel(ctx), cmd.TaskID)
	return &DeleteResult{}, nil
}

// closed ends what the compaction of a closed task left, before its context is
// deleted. No host is left to confirm or to be offered anything, and nothing is
// sent: one of which nothing was asked is taken back, one never confirmed is
// given up, and a confirmed one counts as retired. What cannot be ended is
// answered by the deletion.
func (c *Continuity) closed(ctx context.Context, binding session.Binding) {
	c.settle(ctx, binding)
	current, found, err := c.deps.Store.Load(ctx, binding)
	ask, ok := current.SummaryAsk()
	if err != nil || !found || !ok || ask.Binding != binding {
		return
	}
	cmd := compactCommand(ask)
	switch {
	case current.Unconfirmed():
		_ = c.compaction.giveUp(context.WithoutCancel(ctx), cmd)
	case current.ConfirmedByHost():
		_ = c.compaction.retired(context.WithoutCancel(ctx), cmd)
	}
}
