package delivery

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// cancel gives up a search or a transfer and every later one: the desktop is
// about to end. A package that is being judged is judged to its end. With the kind
// sweep it ends the sweep under way and every later one instead: an update begins.
func (a *Adapter) cancel(_ context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ReleaseDeliveryCancel
	if r.OperationID == "" || envelope.DecodeBody(r, "ReleaseDeliveryCancel", &body) != nil {
		return envelope.InvalidRequest()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if body.Kind != nil {
		a.swept = true
		if a.aside != nil {
			a.aside.stop()
		}
		return answered(wire.Empty{})
	}
	a.cancelled = true
	if w := a.last; w != nil && w.online && !w.verified {
		w.stop()
	}
	return answered(wire.Empty{})
}
