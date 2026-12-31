package connector

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.ComputerConnectorVerificationQuery, *computerv1.ConnectorVerificationState]{
	Request: "ComputerConnectorVerificationQuery", Response: "ComputerConnectorVerificationState", Ended: ended[wire.ComputerConnectorVerificationQuery],
}

// ObserveVerification answers that the connection stands. The trusted desktop
// observes whatever slot is current; a socket stays bound to the very slot that published
// it.
func (s *Server) ObserveVerification(ctx context.Context, in *computerv1.ConnectorVerificationQuery) (*computerv1.ConnectorVerificationState, error) {
	observed, err := s.session.ObserveVerification(ctx, s.slot, binding(in.GetBinding()))
	if err != nil {
		return nil, err
	}
	return state(observed), nil
}
