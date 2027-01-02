package ledger

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Intent marks that a Send may follow. One that could not be proven is never
// answered as done later in this process, whatever can be read: a repeated sync
// does not prove what a failed one lost.
func (c *Capability) Intent(ctx context.Context, id string) (operation.Record, bool, error) {
	record, wrote, err := c.apply(ctx, id, change{
		leased: true,
		intent: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Intend(held, found, id, at)
		},
	})
	if err != nil {
		return operation.Record{}, false, err
	}
	return record, wrote, nil
}
