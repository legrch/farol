package delivery

import (
	"context"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// cancel gives up a search or a transfer and every later one: the desktop is
// about to end. A package that is being judged is judged to its end. With the kind
// sweep it ends the sweep under way and every later one instead.
func (a *Adapter) cancel(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ReleaseDeliveryCancel
	if r.OperationID == "" || envelope.DecodeBody(r, "ReleaseDeliveryCancel", &body) != nil {
		return envelope.InvalidRequest()
	}
	if body.Kind != nil {
		return a.endSweep(ctx)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cancelled = true
	if w := a.last; w != nil && w.online && !w.verified {
		w.stop()
	}
	return answered(wire.Empty{})
}

// endSweep agrees only once no sweep runs and none can begin: an update waits for
// that, also when it never learned that a sweep had begun.
func (a *Adapter) endSweep(ctx context.Context) (*envelope.Outcome, error) {
	a.mu.Lock()
	a.swept = true
	w := a.aside
	a.mu.Unlock()
	if w == nil {
		return answered(wire.Empty{})
	}
	w.stop()
	late := time.NewTimer(a.bound)
	defer late.Stop()
	select {
	case <-w.done:
		return answered(wire.Empty{})
	case <-late.C:
	case <-ctx.Done():
	}
	return refused("update_delivery_busy")
}
