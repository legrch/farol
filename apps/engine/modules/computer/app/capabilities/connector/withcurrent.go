package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// WithCurrent inspects the binding under the owner and host gates.
func (c *Capability) WithCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	return c.withCurrent(ctx, inspect)
}

// Lent is the owner of one slot as another module's operations on it ask for
// its current publication. A nil Owner has none.
type Lent struct {
	Owner *Capability
}

// WithPublication runs inspect under the slot owner's current-publication gate;
// bound reports a slot with a task binding. inspect copies values only.
func (l Lent) WithPublication(ctx context.Context, inspect func(bound bool) error) error {
	return l.Owner.WithCurrent(ctx, func(binding *authority.Binding) error { return inspect(binding != nil) })
}

// Published refuses a slot whose owner has no task binding now.
func (l Lent) Published(ctx context.Context) error {
	return l.WithPublication(ctx, func(bound bool) error {
		if !bound {
			return workspace.Unavailable()
		}
		return nil
	})
}
