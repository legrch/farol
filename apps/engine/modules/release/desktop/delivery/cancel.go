package delivery

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// cancel gives up a search or a transfer and every later one: the desktop is
// about to end. A package that is being judged is judged to its end.
func (a *Adapter) cancel(_ context.Context, r envelope.Request) (*envelope.Outcome, error) {
	if r.OperationID == "" || envelope.DecodeBody(r, "Empty", &struct{}{}) != nil {
		return envelope.InvalidRequest()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cancelled = true
	if w := a.last; w != nil && w.online && !w.verified {
		w.stop()
	}
	return answered(wire.Empty{})
}
