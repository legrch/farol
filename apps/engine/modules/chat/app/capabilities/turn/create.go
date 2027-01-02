package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Create admits one turn. The claim and the whole admission share one critical
// section. After an error the turn may exist.
func (c *Capability) Create(ctx context.Context, asked capabilityport.NewTurn) (*capabilityport.CreateResult, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if err := c.claim(ctx, asked.OperationID); err != nil {
		return nil, err
	}
	handle, binding, err := c.admit(ctx, asked, nil)
	if err != nil {
		return nil, err
	}
	return &capabilityport.CreateResult{
		Handle:  handle,
		Binding: binding,
	}, nil
}
