package prepared

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Cancel removes the copies and, of a preview that was never sent, discards the
// record. Neither a record nor a copy that stayed fails the call.
func (c *Capability) Cancel(ctx context.Context, params capabilityport.CancelParams) (*capabilityport.PreparedCancellation, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !operation.Identifier(params.ID) {
		return nil, ErrUnavailable
	}
	return c.cancel(ctx, params.ID, params.KeepRecord), nil
}
