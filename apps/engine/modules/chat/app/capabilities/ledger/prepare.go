package ledger

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Prepare records that a preview may be sent.
func (c *Capability) Prepare(ctx context.Context, id string, kind operation.Kind) (operation.Record, error) {
	record, _, err := c.apply(ctx, id, change{
		leased: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Prepare(held, found, id, kind, at)
		},
	})
	if err != nil {
		return operation.Record{}, err
	}
	return record, nil
}
