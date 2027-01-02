package effect

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// idle refuses while any task writes to the granted folder, or may. It counts
// tasks the grant does not show, of a Chat or another policy, too: two workers
// in one folder are worse than telling that there is one. Nothing else is told.
// The journal asks again when it stores the intent, for a Chat does not wait here.
func (c *Capability) idle(ctx context.Context, client task.Client, grant *capabilityport.HandoffGrant) error {
	stored, err := c.d.Journal.List(ctx)
	if err != nil {
		return domain.ErrUnknown
	}
	folder := grant.Selection.Binding().Writer
	for _, found := range stored {
		t := found.Snapshot.Task
		if !t.Occupies(folder, found.Snapshot.Pending, found.ReleasedAt != 0) {
			continue
		}
		if !client.Owns(t.Admission().Binding) {
			return domain.ErrBusy
		}
		if found.Unstarted {
			if err := c.d.Observation.Reject(ctx, found.Snapshot); err != nil {
				return domain.ErrBusy
			}
			continue
		}
		if !c.visible(grant, t.Binding(), t.Parent(), t.Admission().Binding) {
			return domain.ErrBusy
		}
		// It may have ended since anybody looked.
		if refreshed, err := c.d.Observation.Refresh(ctx, capabilityport.RefreshParams{
			Grant:  grant,
			Before: &found.Snapshot,
		}); err != nil || refreshed.Snapshot.Task.Occupies(folder, refreshed.Snapshot.Pending, false) {
			return domain.ErrBusy
		}
	}
	return nil
}
