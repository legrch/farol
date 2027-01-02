package lifecycle

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

type DepartMemberCommand struct {
	// EffectsUnresolved keeps the member's marker as history.
	EffectsUnresolved bool
}

// DepartMember ends the membership. It is refused under the member's own calls: the
// lifetime is held until they have returned.
func (c *Service) DepartMember(ctx context.Context, cmd DepartMemberCommand) error {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	switch {
	case c.member == nil || c.left:
		return domain.ErrLifecycleUnjoined
	case c.calls > 0:
		return domain.ErrLifecycleBusy
	}
	c.left = true
	return c.deps.Root.Leave(ctx, capabilityport.LeaveParams{
		Member:            c.member,
		EffectsUnresolved: cmd.EffectsUnresolved,
	})
}
