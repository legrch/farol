package connection

import (
	"context"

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
	command := service.ConnectCommand{TunnelID: in.GetTunnelId(), Revision: in.GetRevision(), ComputerID: in.GetComputerId(), AfterStops: in.AfterStops, Fixture: in.GetFixture()}
	if in.Key != nil {
		// The message would print the key, so it gives it up.
		key := connector.NewSecret(*in.Key)
		command.Key, in.Key = &key, nil
	}
	if named := in.GetRecovery(); named != nil {
		command.Recovery = &connector.KeyRecovery{Generation: named.GetGeneration(), Revision: named.GetRevision(), TunnelID: named.TunnelId}
	}
	result, err := s.owner.Connect(ctx, command)
	if err != nil {
		return nil, err
	}
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	effects := result.Effects()
	out := &computerv1.ConnectorConnected{
		Credentials: effects.Credentials, Connection: effects.Connection, RecoveryDisposition: effects.RecoveryDisposition,
		Status: statuses[result.Status], Code: optional(result.Code), Step: string(result.Step),
		RetryAtMillis: millis(result.RetryAt), State: state, Attempt: attempt(result.Attempt), Evidence: evidence(result.Evidence), StopSettles: stopSettles(result.Outcome)}
	if read := result.Polling; read != nil {
		out.CheckedRuntime = optional(read.Runtime)
		out.CheckedComputer = &read.ComputerGeneration
		out.Polling = &computerv1.ConnectorPollingState{Binding: binding(read.Binding), State: read.State, ObservedAtMillis: read.ObservedAtMillis}
	}
	if held := result.Recovery; effects.RecoveryDisposition == "held" && held != nil {
		out.Recovery = &computerv1.CustodyRecovery{Generation: held.Generation, Revision: held.Revision}
		if held.TunnelID != nil {
			named := text(*held.TunnelID)
			out.Recovery.TunnelId = &named
		}
	}
	return out, nil
}
