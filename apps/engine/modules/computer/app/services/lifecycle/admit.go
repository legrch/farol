package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// AdmitCommand carries the digest of the launch file the connection serves.
type AdmitCommand struct {
	Digest string
}

type AdmitResult struct{}

// Admit makes the connection a member, once.
func (c *Service) Admit(ctx context.Context, cmd AdmitCommand) (*AdmitResult, error) {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	switch {
	case c.member != nil || c.left:
		return nil, domain.ErrLifecycleJoined
	case c.deps.Root == nil:
		return nil, domain.ErrLifecycleAbsent
	}
	joined, err := c.deps.Root.Join(ctx, cmd.Digest)
	if err != nil {
		return nil, err
	}
	c.member = joined
	return &AdmitResult{}, nil
}
