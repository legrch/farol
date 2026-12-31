package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// ReadEvents reads the frames of a retained turn that follow after.
func (c *Capability) ReadEvents(ctx context.Context, handle string, after uint64) ([]stream.Frame, error) {
	held, err := c.find(handle)
	if err != nil {
		return nil, err
	}
	frames, err := held.live.Events(ctx, after)
	if err != nil {
		return nil, err
	}
	return frames, nil
}
