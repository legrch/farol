package connection

import (
	"context"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var signalling = invocation.Call[wire.ComputerConnectorSignal, *computerv1.ConnectorSignalled]{
	Request: "ComputerConnectorSignal", Response: "ComputerConnectorSignalled", Ended: ended[wire.ComputerConnectorSignal],
}

// Signal passes one event of the host. What a check found is told by Observe.
func (s *Server) Signal(ctx context.Context, in *computerv1.ConnectorSignal) (*computerv1.ConnectorSignalled, error) {
	s.owner.Signal(ctx, connectioncap.Event(in.GetKind()))
	return &computerv1.ConnectorSignalled{Status: "done"}, nil
}
