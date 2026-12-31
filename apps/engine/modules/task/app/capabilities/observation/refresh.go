package observation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Refresh asks Codex about an unknown outcome and a running turn, and stores what
// it saw. Observed says that the task is as it is now: it has ended, or its turn
// was just seen. The caller holds the lifetime's turnstile.
func (c *Capability) Refresh(ctx context.Context, grant *capability.HandoffGrant, before *repo.Snapshot) (now *repo.Snapshot, observed bool, err error) {
	if before.Pending != "" {
		settled, running, err := c.settle(ctx, grant, before)
		if err != nil {
			return before, false, nil
		}
		if before = settled; before.Pending != "" {
			return before, running, nil
		}
	}
	if before.Task.Lifecycle() != task.Running {
		return before, true, nil
	}
	var storeErr error
	failed := c.d.Lifetime.Read(ctx, capability.HandoffScope{Grant: grant, Turn: before.Task.Admission().Binding.Current()}, func(ctx context.Context, turn capability.HandoffTurn, route capability.SelectedJournal) error {
		seen, err := look(ctx, turn, grant.Selection.Binding(), before.Task.Reference())
		if err != nil {
			return err
		}
		next, err := before.Task.Observe(seen.Reference, seen.Lifecycle, seen.Result)
		if err != nil {
			return err
		}
		// Read can reconnect on a provider failure. Never repeat a journal
		// write whose outcome is unknown, or publish an unchanged poll.
		if next != before.Task {
			storeErr = route.Observe(context.WithoutCancel(ctx), repo.ObserveParams{Snapshot: *before, Task: next})
		}
		return nil
	})
	if failed != nil || storeErr != nil {
		return before, false, nil
	}
	now, err = c.Find(ctx, grant, before.Task.ID())
	return now, err == nil, err
}
