package custody

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Claim consumes a challenge before the one Send.
func (s *Server) Claim(ctx context.Context, in *computerv1.CustodyClaim) (*computerv1.CustodyAnswer, error) {
	command := service.ClaimCommand{Attempt: in.GetAttempt(), Scope: scope(in.GetScope())}
	if asked := in.GetSeparate(); asked != nil {
		b := asked.GetBinding()
		command.Separate = &service.Separate{
			Scope: separateScope(asked.GetExpected()),
			Binding: wire.Binding{BuildID: b.GetBuildId(), ProfileID: b.GetProfileId(), BackendGeneration: b.GetBackendGeneration(),
				RuntimeID: b.GetRuntimeId(), ConnectorGeneration: b.GetConnectorGeneration()},
		}
	}
	result, err := s.custody.Claim(ctx, command)
	if err != nil {
		return nil, err
	}
	return s.answered(ctx, result.Outcome)
}
