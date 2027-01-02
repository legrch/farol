package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// AdmitCommand carries the digest of the launch file the connection serves.
type AdmitCommand struct {
	Digest string
}

// Admit makes the connection a member, once.
func (c *Service) Admit(ctx context.Context, cmd AdmitCommand) error {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	switch {
	case c.member != nil || c.left:
		return domain.ErrLifecycleJoined
	case c.deps.Root == nil:
		return domain.ErrLifecycleAbsent
	}
	joined, err := c.deps.Root.Join(ctx, cmd.Digest)
	if err != nil {
		return err
	}
	c.member = joined
	return nil
}
