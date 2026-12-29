package connection

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var starting = invocation.Call[wire.ComputerConnectorStart, *computerv1.ConnectorStarted]{
	Request: "ComputerConnectorStart", Response: "ComputerConnectorStarted", Ended: ended[wire.ComputerConnectorStart],
}

// Start starts the connector, repairs it or makes the first start of a host
// without a window. Only a start can be the folder flow's.
func (s *Server) Start(ctx context.Context, in *computerv1.ConnectorStart) (*computerv1.ConnectorStarted, error) {
	resume := in.GetResume()
	if resume && in.GetKind() != "start" {
		return nil, errRequest
	}
	result, err := s.owner.Start(ctx, service.StartCommand{Repair: in.GetKind() == "repair", Launch: in.GetKind() == "launch", Resume: resume})
	if err != nil {
		return nil, err
	}
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	return &computerv1.ConnectorStarted{Status: statuses[result.Status], Code: optional(result.Code),
		RetryAtMillis: millis(result.RetryAt), State: state, Attempt: attempt(result.Attempt), Evidence: evidence(result.Evidence), StopSettles: stopSettles(result.Outcome)}, nil
}
