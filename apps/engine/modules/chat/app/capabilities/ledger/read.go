package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// FindRecord answers the stored record. It permits nothing: a record that only could
// be read may not survive a crash.
func (c *Capability) FindRecord(ctx context.Context) (*operation.Record, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	record, err := c.parts.Records.FindOperation(ctx)
	if err != nil {
		return nil, unread(err)
	}
	return record, nil
}
