package stop

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Status is the durable record of original stops.
func (o *Capability) Status(ctx context.Context) (journal.StopLedger, error) {
	if o == nil || o.store == nil || ctx == nil || ctx.Err() != nil {
		return journal.StopLedger{}, domain.ErrStopRefused
	}
	return o.store.ObserveStopLedger(ctx)
}
