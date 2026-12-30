package lifecycle

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type DepartCommand struct {
	// EffectsUnresolved keeps the member's marker as history.
	EffectsUnresolved bool
}

type DepartResult struct{}

// Depart ends the membership. It is refused under the member's own calls: the
// lifetime is held until they have returned.
func (c *Connection) Depart(ctx context.Context, cmd DepartCommand) (*DepartResult, error) {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	switch {
	case c.member == nil || c.left:
		return nil, domain.ErrUnjoined
	case c.calls > 0:
		return nil, domain.ErrBusy
	}
	c.left = true
	if _, err := ForMember(c.owner, c.member).Leave(ctx, LeaveCommand{EffectsUnresolved: cmd.EffectsUnresolved}); err != nil {
		return nil, err
	}
	return &DepartResult{}, nil
}
