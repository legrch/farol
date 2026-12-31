package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// SampleHealth runs the same judged check as the desktop.
func (c *Capability) SampleHealth(ctx context.Context, runtime string) (*tunnel.Polling, string) {
	answer, err := c.Check(ctx, runtime)
	if err != nil {
		return nil, tunnel.CodeUnjudged
	}
	return answer.Polling, answer.Refused
}
