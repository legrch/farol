package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

type DepartCommand struct {
	// EffectsUnresolved keeps the member's marker as history.
	EffectsUnresolved bool
}

// Depart ends the membership. It is refused under the member's own calls: the
// lifetime is held until they have returned.
func (c *Service) Depart(ctx context.Context, cmd DepartCommand) error {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	switch {
	case c.member == nil || c.left:
		return domain.ErrLifecycleUnjoined
	case c.calls > 0:
		return domain.ErrLifecycleBusy
	}
	c.left = true
	return c.deps.Root.Leave(ctx, c.member, cmd.EffectsUnresolved)
}
