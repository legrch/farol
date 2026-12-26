//go:build unix

package verification

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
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

// Ended is whether the process of that id that wrote a record is no more: there is
// none, or one that began after it. A start that only reads otherwise proves
// nothing: it may have been written in another zone.
func (e *Extractions) Ended(ctx context.Context, pid, written int64) bool {
	now, present, err := e.start(ctx, pid)
	if err != nil || pid == e.own {
		return false
	}
	return !present || lease.Seen{Known: true, Present: true, StartedAt: now.StartedAt}.StartedAfter(written)
}

// Gone is whether there is certainly no process of that id.
func (e *Extractions) Gone(ctx context.Context, pid int64) bool {
	_, present, err := e.start(ctx, pid)
	return err == nil && !present
}

// Booted is when this machine last started.
func (*Extractions) Booted() (int64, bool) { return booted() }
