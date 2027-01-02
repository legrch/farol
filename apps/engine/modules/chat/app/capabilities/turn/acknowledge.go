package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Acknowledge says that the result of a retained turn was delivered.
func (c *Capability) Acknowledge(ctx context.Context, params capabilityport.AcknowledgeParams) error {
	held, err := c.find(params.Handle)
	if err != nil {
		return err
	}
	return held.live.AcknowledgeResult(ctx, capabilityport.AcknowledgeResultParams{
		Binding:  held.binding,
		ResultID: params.ResultID,
	})
}
