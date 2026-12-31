package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// AcknowledgeFrame says that the one frame of sequence was taken, and none before
// it.
func (c *Capability) AcknowledgeFrame(ctx context.Context, handle string, sequence uint64) (stream.AckStatus, error) {
	held, err := c.find(handle)
	if err != nil {
		return "", err
	}
	status, err := held.live.AcknowledgeFrame(ctx, sequence)
	if err != nil {
		return "", err
	}
	return status, nil
}
