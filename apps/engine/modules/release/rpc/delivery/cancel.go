package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var cancelling = invocation.Call[wire.ReleaseDeliveryCancel, *releasev1.DeliveryCancelled]{
	Request: "ReleaseDeliveryCancel", Response: "Empty", Ended: ended[wire.ReleaseDeliveryCancel],
}

// Cancel gives up what is on the network, or with the kind sweep the sweep.
func (s *Server) Cancel(ctx context.Context, in *releasev1.DeliveryCancel) (*releasev1.DeliveryCancelled, error) {
	if _, err := s.works.Cancel(ctx, work.CancelCommand{Sweep: in.Kind != nil}); err != nil {
		return nil, err
	}
	return &releasev1.DeliveryCancelled{}, nil
}
