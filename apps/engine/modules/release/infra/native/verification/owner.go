//go:build unix

package verification

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

var _ client.DeliveryProcesses = (*Extractions)(nil)

// Self is this process as a record names it.
func (e *Extractions) Self(ctx context.Context) (delivery.Producer, error) {
	own, present, err := e.start(ctx, e.own)
	if err != nil || !present {
		return delivery.Producer{}, errors.Join(errStart, err)
	}
	return delivery.Producer{PID: own.PID, Start: *own.Started}, nil
}

// Ended is whether there is no process of that id. A start that reads otherwise
// proves nothing: it may have been written in another zone.
func (e *Extractions) Ended(ctx context.Context, pid int64) bool {
	_, present, err := e.start(ctx, pid)
	return err == nil && !present && pid != e.own
}
