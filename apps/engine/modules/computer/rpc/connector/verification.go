package connector

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.ComputerConnectorVerificationQuery, *computerv1.ConnectorVerificationState]{
	Request: "ComputerConnectorVerificationQuery", Response: "ComputerConnectorVerificationState", Ended: ended[wire.ComputerConnectorVerificationQuery],
}

// ObserveVerification answers what is verified. The trusted desktop observes
// whatever slot is current; a socket stays bound to the very slot that published
// it.
func (s *Server) ObserveVerification(ctx context.Context, in *computerv1.ConnectorVerificationQuery) (*computerv1.ConnectorVerificationState, error) {
	observed, err := s.session.ObserveVerification(ctx, service.ObserveVerificationQuery{Slot: s.slot, Binding: binding(in.GetBinding()), CheckID: in.CheckId})
	if err != nil {
		return nil, err
	}
	return state(observed.State), nil
}
