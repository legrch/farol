package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// The reads pass on capability.ErrBusy, after which the same read may be asked
// again.

// Read reads the result of a turn that has ended.
func (c *Capability) Read(ctx context.Context, handle string) (*capabilityport.ReadResult, error) {
	held, err := c.find(handle)
	if err != nil {
		return nil, err
	}
	result, err := held.live.Result(ctx)
	if err != nil {
		return nil, err
	}
	if result == nil || result.Binding != held.binding {
		return nil, domain.ErrTurnCorrelation
	}
	return &capabilityport.ReadResult{
		Binding: held.binding,
		Result:  *result,
	}, nil
}
