package ledger

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Intent marks that a Send may follow. One that could not be proven is never
// answered as done later in this process, whatever can be read: a repeated sync
// does not prove what a failed one lost.
func (c *Capability) Intent(ctx context.Context, id string) (*capabilityport.IntentResult, error) {
	record, wrote, err := c.apply(ctx, id, change{
		leased: true,
		intent: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Intend(held, found, id, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &capabilityport.IntentResult{
		Record:  record,
		Granted: wrote,
	}, nil
}
