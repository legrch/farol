package ledger

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Retain completes an admitted intent without taking another lease.
func (c *Capability) Retain(ctx context.Context, params capabilityport.RetainLedgerParams) (operation.Record, error) {
	record, _, err := c.apply(ctx, params.ID, change{
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			if params.BeforeDispatch {
				return operation.Refuse(held, found, params.ID, params.Result, at)
			}
			return operation.Retain(held, found, params.ID, params.Result, at)
		},
	})
	if err != nil {
		return operation.Record{}, err
	}
	return record, nil
}
