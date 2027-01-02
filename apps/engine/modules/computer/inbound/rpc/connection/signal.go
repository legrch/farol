package connection

import (
	"context"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var signalling = invocation.Call[wire.ComputerConnectorSignal, *computer.ConnectorSignalled]{
	Response: "ComputerConnectorSignalled",
}

// Signal passes one event of the host. What a check found is told by Observe.
func (s *Server) Signal(ctx context.Context, in *computer.ConnectorSignal) (*computer.ConnectorSignalled, error) {
	s.owner.Signal(ctx, connectioncap.Event(in.GetKind()))
	return &computer.ConnectorSignalled{Status: "done"}, nil
}
