package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Create admits one turn. The claim and the whole admission share one critical
// section. After an error the turn may exist.
func (c *Capability) Create(ctx context.Context, asked capabilityport.NewTurn) (string, turn.TurnBinding, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if err := c.claim(ctx, asked.OperationID); err != nil {
		return "", turn.TurnBinding{}, err
	}
	return c.admit(ctx, asked, nil)
}
