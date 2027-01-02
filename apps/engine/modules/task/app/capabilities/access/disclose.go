package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Disclose rechecks the publication and the live slot after the read.
func (c *Capability) Disclose(ctx context.Context, input capabilityport.DiscloseParams) error {
	by, grant := input.Party, input.Grant

	recheck := grant.Authority.Recheck
	if !grant.Control {
		recheck = grant.RecheckJournal
		if recheck == nil {
			return domain.ErrUnavailable
		}
	}
	if err := recheck(ctx, grant.Selection.Binding()); err != nil {
		return err
	}
	control, err := c.Covers(ctx, capabilityport.CoversParams{
		Party: by,
		Grant: grant,
	})
	if err != nil || grant.Control && !control {
		return domain.ErrUnavailable
	}
	if !c.d.Clock.Now().Before(grant.ExpiresAt) {
		return domain.ErrUnavailable
	}
	return by.Caller(ctx)
}
