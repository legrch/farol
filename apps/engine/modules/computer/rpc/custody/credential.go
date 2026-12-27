package custody

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Configure changes the tunnel, the key or both, or settles a failed change.
func (s *Server) Configure(ctx context.Context, in *computerv1.CustodyConfigure) (*computerv1.CustodyAnswer, error) {
	command := service.ConfigureCommand{TunnelID: in.GetTunnelId()}
	if in.Key != nil {
		// The message would print the key; from here on only the secret holds it.
		key := connector.NewSecret(*in.Key)
		command.Key, in.Key = &key, nil
	}
	if setup := in.GetSetup(); setup != nil {
		command.Setup = &service.Setup{}
		if named := setup.GetRecovery(); named != nil {
			command.Setup.Recovery = &service.Recovery{Generation: named.GetGeneration(), Revision: named.GetRevision(), TunnelID: named.TunnelId}
		}
	}
	result, err := s.custody.Configure(ctx, command)
	if err != nil {
		return nil, err
	}
	out, err := s.answered(ctx, result.Outcome)
	if err != nil {
		return nil, err
	}
	if held := result.Recovery; held != nil {
		out.Recovery = &computerv1.CustodyRecovery{Generation: held.Generation, Revision: held.Revision, TunnelId: held.TunnelID}
	}
	return out, nil
}
