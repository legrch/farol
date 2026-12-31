package ledger

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Retain completes an admitted intent without taking another lease.
func (c *Capability) Retain(ctx context.Context, id string, result operation.Result, beforeDispatch bool) (operation.Record, error) {
	record, _, err := c.apply(ctx, id, change{
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			if beforeDispatch {
				return operation.Refuse(held, found, id, result, at)
			}
			return operation.Retain(held, found, id, result, at)
		},
	})
	if err != nil {
		return operation.Record{}, err
	}
	return record, nil
}
