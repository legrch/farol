package observation

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Refresh asks Codex about an unknown outcome and a running turn, and stores what
// it saw. Observed says that the task is as it is now: it has ended, or its turn
// was just seen. The caller holds the lifetime's turnstile.
func (c *Capability) Refresh(ctx context.Context, input capabilityport.RefreshParams) (*capabilityport.RefreshResult, error) {
	grant, before := input.Grant, input.Before

	if before.Pending != "" {
		settled, running, err := c.settle(ctx, grant, before)
		if err != nil {
			return &capabilityport.RefreshResult{
				Snapshot: before,
				Observed: false,
			}, nil
		}
		if before = settled; before.Pending != "" {
			return &capabilityport.RefreshResult{
				Snapshot: before,
				Observed: running,
			}, nil
		}
	}
	if before.Task.Lifecycle() != task.Running {
		return &capabilityport.RefreshResult{
			Snapshot: before,
			Observed: true,
		}, nil
	}
	var storeErr error
	failed := c.d.Lifetime.Read(ctx, capabilityport.HandoffScope{
		Grant: grant,
		Turn:  before.Task.Admission().Binding.Current(),
	}, func(ctx context.Context, turn capabilityport.HandoffTurn, route capabilityport.SelectedJournal) error {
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
			storeErr = route.RecordObservation(context.WithoutCancel(ctx), repoport.RecordObservationParams{
				Snapshot: *before,
				Task:     next,
			})
		}
		return nil
	})
	if failed != nil || storeErr != nil {
		return &capabilityport.RefreshResult{
			Snapshot: before,
			Observed: false,
		}, nil
	}
	now, err := c.Find(ctx, capabilityport.FindParams{
		Grant:  grant,
		TaskID: before.Task.ID(),
	})
	if err != nil {
		return nil, err
	}
	return &capabilityport.RefreshResult{
		Snapshot: now,
		Observed: true,
	}, nil
}
