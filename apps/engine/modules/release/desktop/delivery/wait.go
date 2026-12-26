package delivery

import (
	"context"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/exchange"
)

// wait answers once the work ended or moved on, more of an archive arrived, or
// the deadline of the request came, which changes nothing about the work.
func (a *Adapter) wait(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ReleaseDeliveryWait
	if envelope.DecodeBody(r, "ReleaseDeliveryWait", &body) != nil {
		return envelope.InvalidRequest()
	}
	until, err := exchange.Deadline(envelope.Uint(body.DeadlineMillis))
	if err != nil {
		return envelope.InvalidRequest()
	}
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	a.mu.Lock()
	w := a.last
	if w == nil || w.id != body.Work {
		w = a.aside
	}
	a.mu.Unlock()
	if w == nil || w.id != body.Work {
		return refused("update_delivery_other_work")
	}
	tick := time.NewTicker(a.every)
	defer tick.Stop()
	for {
		a.mu.Lock()
		moved, changed := w.over || w.stage != w.told, w.changed
		a.mu.Unlock()
		if moved {
			return a.tell(w)
		}
		select {
		case <-w.done:
		case <-changed:
		case <-ctx.Done():
			return a.tell(w)
		case <-tick.C:
			a.mu.Lock()
			more := w.received != w.toldReceived
			a.mu.Unlock()
			if more {
				return a.tell(w)
			}
		}
	}
}

func (a *Adapter) tell(w *work) (*envelope.Outcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.told, w.toldReceived = w.stage, w.received
	return answered(stateOf(w))
}
