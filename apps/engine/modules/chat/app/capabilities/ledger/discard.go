package ledger

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Discard ends a preview that was never sent.
func (c *Capability) Discard(ctx context.Context, id string) (operation.Record, error) {
	record, _, err := c.apply(ctx, id, change{
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Discard(held, found, id, at)
		},
	})
	if err != nil {
		return operation.Record{}, err
	}
	return record, nil
}
