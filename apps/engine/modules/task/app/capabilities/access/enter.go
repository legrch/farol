package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Enter asks the caller, then reads the live grant. Nothing is read for a caller
// that may not see.
func (c *Capability) Enter(ctx context.Context, by capabilityport.HandoffParty) (*capabilityport.HandoffGrant, error) {
	if err := asked(ctx, by.Caller); err != nil {
		return nil, err
	}
	grant, err := c.Current(ctx, by.Grants)
	if err != nil {
		return nil, err
	}
	control, err := c.Covers(ctx, capabilityport.CoversParams{
		Party: by,
		Grant: grant,
	})
	// The saved route is the only folder here, so one that is refused for itself
	// is no handoff at all.
	if task.RowAlone(err) {
		err = domain.ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	// A reader without a usable shell may only consult the saved journal.
	current := *grant
	current.Control = grant.Control && control
	return &current, nil
}

// asked asks the caller. Nothing is read for one that may not ask.
func asked(ctx context.Context, caller capabilityport.HandoffCaller) error {
	if caller == nil {
		return domain.ErrUnavailable
	}
	return caller(ctx)
}
