package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// AcknowledgeFrame says that the one frame of sequence was taken, and none before
// it.
func (c *Capability) AcknowledgeFrame(ctx context.Context, params capabilityport.AcknowledgeFrameParams) (stream.AckStatus, error) {
	held, err := c.find(params.Handle)
	if err != nil {
		return "", err
	}
	status, err := held.live.AcknowledgeFrame(ctx, params.Sequence)
	if err != nil {
		return "", err
	}
	return status, nil
}
