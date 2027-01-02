package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// AdmitMemberCommand carries the digest of the launch file the connection serves.
type AdmitMemberCommand struct {
	Digest string
}

// AdmitMember makes the connection a member, once.
func (c *Service) AdmitMember(ctx context.Context, cmd AdmitMemberCommand) error {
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
