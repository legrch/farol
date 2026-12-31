package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Read answers the stored record. It permits nothing: a record that only could
// be read may not survive a crash.
func (c *Capability) Read(ctx context.Context) (operation.Record, bool, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if ctx.Err() != nil {
		return operation.Record{}, false, ErrUnavailable
	}
	record, found, err := c.parts.Records.Load(ctx)
	if err != nil {
		return operation.Record{}, false, unread(err)
	}
	return record, found, nil
}
