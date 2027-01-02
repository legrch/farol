package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// ReadEvents reads the frames of a retained turn that follow after.
func (c *Capability) ReadEvents(ctx context.Context, params capabilityport.ReadEventsParams) ([]stream.Frame, error) {
	held, err := c.find(params.Handle)
	if err != nil {
		return nil, err
	}
	frames, err := held.live.Events(ctx, params.After)
	if err != nil {
		return nil, err
	}
	return frames, nil
}
