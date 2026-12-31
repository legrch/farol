package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Disclose rechecks the publication and the live slot after the read.
func (c *Capability) Disclose(ctx context.Context, by capability.HandoffParty, grant *capability.HandoffGrant) error {
	recheck := grant.Authority.Recheck
	if !grant.Control {
		recheck = grant.RecheckJournal
		if recheck == nil {
			return task.ErrUnavailable
		}
	}
	if err := recheck(ctx, grant.Selection.Binding()); err != nil {
		return err
	}
	control, err := c.Covers(ctx, by, grant)
	if err != nil || grant.Control && !control {
		return task.ErrUnavailable
	}
	if !c.d.Clock.Now().Before(grant.ExpiresAt) {
		return task.ErrUnavailable
	}
	return by.Caller(ctx)
}
