package continuity

import (
	"cmp"
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Recover shows the saved context of each live tab after the launch fence
// check. It recovers once: what a start makes of the context store is done once,
// here, and what it concluded is kept for as long as the engine runs. A recovery
// that failed, or that its caller's end cut off, concludes nothing; only the cut
// off one may be run again. loaded says that the registry was really read.
func (c *Capability) Recover(ctx context.Context, tasks []string, loaded bool) (capability.ContextRecovery, error) {
	var none capability.ContextRecovery
	if c == nil {
		return none, errNoStore
	}
	end, err := c.take(ctx)
	if err != nil {
		return none, err
	}
	defer end()
	if err := ctx.Err(); err != nil {
		return none, err
	}
	unchanged := capability.ContextRecovery{Shown: map[string]conversation.ContextSummary{}}
	if c.attempted {
		return unchanged, nil
	}
	standing, err := c.deps.Fences.Standing(ctx)
	// An answer of a cut off listing is not what stands.
	if cut := ctx.Err(); cut != nil {
		return none, cut
	}
	// Records that cannot be listed count as standing.
	if err == nil && !standing {
		c.conclude(session.Fence{Status: session.FenceUntouched})
		return unchanged, nil
	}
	shows, fence, err := c.restore(ctx, tasks, loaded)
	// What a cut off restore concluded is not what the store holds.
	if cut := ctx.Err(); cut != nil {
		return none, cut
	}
	if err != nil {
		return c.unread(), nil
	}
	c.conclude(fence)
	return capability.ContextRecovery{Restored: true, Shown: shows}, nil
}

// unread ends the one recovery of a store that could not be restored.
func (c *Capability) unread() capability.ContextRecovery {
	c.attempted = true
	return capability.ContextRecovery{Code: session.StateUnreadable, Shown: map[string]conversation.ContextSummary{}}
}

func (c *Capability) conclude(fence session.Fence) {
	c.attempted, c.fence = true, fence
	c.follow = fence.Lowers()
	close(c.concluded)
}

// restore runs before any work is admitted: it reads what each task shows,
// removes what closed tasks left, only when the registry was read, and then
// reconciles the fence with what is left, which takes down theirs. The caller's
// end leaves the rest to the next start, and nothing is recorded. What it shows
// names every task with something to show; a task without one shows none.
func (c *Capability) restore(ctx context.Context, tasks []string, loaded bool) (map[string]conversation.ContextSummary, session.Fence, error) {
	live := session.Inventory{Loaded: loaded, Tasks: tasks}
	c.settleAll(ctx, live, session.StoredBinding)
	shows := make(map[string]conversation.ContextSummary, len(tasks))
	for _, task := range tasks {
		if view, found := shown(ctx, c.deps.Store, session.StoredBinding(task)); found {
			// A nonpositive epoch is invalid and must never wrap into a valid epoch.
			shows[task] = conversation.ContextSummary{Presence: conversation.Reported, Epoch: uint64(max(view.Epoch, 0)),
				Phase: conversation.ContextStage(view.Phase), Source: conversation.Source(view.Source), Code: view.Code}
		}
	}
	// A sweep that fails leaves its directories for the next start.
	_, _ = c.deps.Tasks.Sweep(ctx, live, session.StoredBinding)
	fence, err := c.reconcile(ctx)
	// What a cut off start read is not what the store holds.
	if err = cmp.Or(err, ctx.Err()); err != nil {
		return nil, session.Fence{}, err
	}
	c.recorded(ctx, *fence)
	return shows, *fence, nil
}

// settleAll settles what earlier processes left, before anything is read of it:
// the turn that asked ended with its process. A closed task's compaction is
// ended, so that the sweep can take its context. A start never sends.
func (c *Capability) settleAll(ctx context.Context, live session.Inventory, bindingFor func(string) session.Binding) {
	tasks, err := c.deps.Tasks.Tasks(ctx)
	if err != nil {
		return
	}
	for _, task := range tasks {
		if ctx.Err() != nil {
			return
		}
		if !task.Readable {
			continue
		}
		if live.Closed(task, bindingFor) {
			c.closed(ctx, task.Binding)
		} else {
			c.settleLeft(ctx, task.Binding)
		}
	}
}

// shown reads what one task shows. A store that cannot be read is shown as
// blocked, never as nothing; a task without a stored session shows none.
func shown(ctx context.Context, store repo.ContextStore, binding session.Binding) (session.View, bool) {
	current, found, err := store.Load(ctx, binding)
	if err != nil {
		return session.Unreadable(err.Error()), true
	}
	if !found {
		return session.View{}, false
	}
	return current.View(), true
}

// recorded keeps what a start concluded, after the fence follows it. A record
// that cannot be written decides nothing.
func (c *Capability) recorded(ctx context.Context, fence session.Fence) {
	recovery := repo.Recovery{At: c.deps.Clock.Now(), Status: string(fence.Status), Code: fence.Code}
	switch {
	case fence.Status == session.FenceReconciled:
		recovery.Unresolved = &fence.Unresolved
	case fence.Code == fenceUnreconciled:
		recovery.Held = &fence.Held
	}
	_ = c.deps.Records.PutRecovery(context.WithoutCancel(ctx), recovery)
}
