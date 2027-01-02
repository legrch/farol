package custody

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Configure changes the tunnel, the key or both, or settles a failed change.
func (s *Server) Configure(ctx context.Context, in *computerv1.CustodyConfigure) (*computerv1.CustodyAnswer, error) {
	request := capabilityport.ChangeParams{TunnelID: in.GetTunnelId()}
	if in.Key != nil {
		// The message would print the key, so it gives it up.
		key := connector.NewSecret(*in.Key)
		request.Key, in.Key = &key, nil
	}
	if setup := in.GetSetup(); setup != nil {
		request.Named = true
		if named := setup.GetRecovery(); named != nil {
			request.Recovery = &connector.KeyRecovery{
				Generation: named.GetGeneration(),
				Revision:   named.GetRevision(),
				TunnelID:   named.TunnelId,
			}
		}
	}
	answer := s.custody.Change(ctx, request)
	out, err := s.answered(ctx, answer)
	if err != nil {
		return nil, err
	}
	if held := answer.Recovery; held != nil {
		out.Recovery = &computerv1.CustodyRecovery{
			Generation: held.Generation,
			Revision:   held.Revision,
			TunnelId:   held.TunnelID,
		}
	}
	return out, nil
}
