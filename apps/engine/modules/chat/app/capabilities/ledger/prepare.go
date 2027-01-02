package ledger

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Prepare records that a preview may be sent.
func (c *Capability) Prepare(ctx context.Context, params capabilityport.PrepareLedgerParams) (operation.Record, error) {
	record, _, err := c.apply(ctx, params.ID, change{
		leased: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Prepare(held, found, params.ID, params.Kind, at)
		},
	})
	if err != nil {
		return operation.Record{}, err
	}
	return record, nil
}
