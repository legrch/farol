package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// cancel gives up what is on the network, or with the kind sweep the sweep.
func (a *Adapter) cancel(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ReleaseDeliveryCancel
	if r.OperationID == "" || envelope.DecodeBody(r, "ReleaseDeliveryCancel", &body) != nil {
		return envelope.InvalidRequest()
	}
	if _, err := a.works.Cancel(ctx, work.CancelCommand{Sweep: body.Kind != nil}); err != nil {
		return refusal(err)
	}
	return answered(wire.Empty{})
}
