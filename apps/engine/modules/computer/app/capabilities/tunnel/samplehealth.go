package tunnel

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// SampleHealth runs the same judged check as the desktop.
func (c *Capability) SampleHealth(ctx context.Context, runtime string) *capabilityport.SampleHealthResult {
	answer, err := c.Check(ctx, runtime)
	if err != nil {
		return &capabilityport.SampleHealthResult{
			Code: tunnel.CodeUnjudged,
		}
	}
	return &capabilityport.SampleHealthResult{
		Polling: answer.Polling,
		Code:    answer.Refused,
	}
}
