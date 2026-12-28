package connection

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var signalling = invocation.Call[wire.ComputerConnectorSignal, *computerv1.ConnectorSignalled]{
	Request: "ComputerConnectorSignal", Response: "ComputerConnectorSignalled", Ended: ended[wire.ComputerConnectorSignal],
}

// Signal passes one event of the host. What a check found is told by Observe.
func (s *Server) Signal(ctx context.Context, in *computerv1.ConnectorSignal) (*computerv1.ConnectorSignalled, error) {
	if _, err := s.owner.Signal(ctx, service.SignalCommand{Event: service.Event(in.GetKind())}); err != nil {
		return nil, err
	}
	return &computerv1.ConnectorSignalled{Status: "done"}, nil
}
