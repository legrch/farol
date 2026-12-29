package lifecycle

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// AdmitCommand carries the digest of the launch file the connection serves.
type AdmitCommand struct{ Digest string }

type AdmitResult struct{}

// Admit makes the connection a member, once.
func (c *Connection) Admit(ctx context.Context, cmd AdmitCommand) (*AdmitResult, error) {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	switch {
	case c.member != nil || c.left:
		return nil, domain.ErrJoined
	case c.lifetime == nil:
		return nil, domain.ErrAbsent
	}
	joined, err := c.lifetime.Join(ctx, JoinCommand(cmd))
	if err != nil {
		return nil, err
	}
	c.member = joined.Member
	return &AdmitResult{}, nil
}

// joined reports a member that has not left.
func (c *Connection) joined() bool {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	return c.member != nil && !c.left
}
