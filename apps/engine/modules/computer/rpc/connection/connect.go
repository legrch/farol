package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var connecting = invocation.Call[wire.ComputerConnectorConnect, *computerv1.ConnectorConnected]{
	Request: "ComputerConnectorConnect", Response: "ComputerConnectorConnected", Ended: ended[wire.ComputerConnectorConnect],
}

// Connect saves the tunnel and its key and starts the connector.
func (s *Server) Connect(ctx context.Context, in *computerv1.ConnectorConnect) (*computerv1.ConnectorConnected, error) {
	command := service.ConnectCommand{TunnelID: in.GetTunnelId()}
	if in.Key != nil {
		// The message would print the key, so it gives it up.
		key := connector.NewSecret(*in.Key)
		command.Key, in.Key = &key, nil
	}
	if named := in.GetRecovery(); named != nil {
		command.Recovery = &capability.KeyRecovery{Generation: named.GetGeneration(), Revision: named.GetRevision(), TunnelID: named.TunnelId}
	}
	result, err := s.owner.Connect(ctx, command)
	if err != nil {
		return nil, err
	}
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	out := &computerv1.ConnectorConnected{Status: statuses[result.Status], Code: optional(result.Code), Step: string(result.Step),
		RetryAtMillis: millis(result.RetryAt), State: state, Attempt: attempt(result.Attempt), Evidence: evidence(result.Evidence),
		ClientGone: proven(result.Gone)}
	if held := result.Recovery; held != nil {
		out.Recovery = &computerv1.CustodyRecovery{Generation: held.Generation, Revision: held.Revision}
		if held.TunnelID != nil {
			named := text(*held.TunnelID)
			out.Recovery.TunnelId = &named
		}
	}
	return out, nil
}
