package lifecycle

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// AdmitCommand carries the digest of the launch file the connection serves.
type AdmitCommand struct{ Digest string }

type AdmitResult struct{}

// Admit makes the connection a member, once.
func (c *Service) Admit(ctx context.Context, cmd AdmitCommand) (*AdmitResult, error) {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	switch {
	case c.member != nil || c.left:
		return nil, domain.ErrJoined
	case c.Root == nil:
		return nil, domain.ErrAbsent
	}
	joined, err := c.Root.Join(ctx, cmd.Digest)
	if err != nil {
		return nil, err
	}
	c.member = joined
	return &AdmitResult{}, nil
}
