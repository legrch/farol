package custody

import (
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// call is one method of the wire: every one answers ComputerCustodyAnswer.
func call[Body any](request string) invocation.Call[Body, *computerv1.CustodyAnswer] {
	return invocation.Call[Body, *computerv1.CustodyAnswer]{
		Request: request, Response: "ComputerCustodyAnswer", Ended: ended[Body],
	}
}

func scope(s *computerv1.CustodyScope) connector.AppScope {
	return connector.AppScope{TunnelID: s.GetTunnelId(), ConnectorGeneration: s.GetConnectorGeneration(),
		ComputerGeneration: s.GetComputerGeneration(), RuntimeGeneration: s.GetRuntimeGeneration(),
		ChallengeSHA256: s.GetChallengeSha256(), BuildID: s.GetBuildId(), WorkspaceID: s.WorkspaceId, AppName: s.GetAppName()}
}

func separateScope(s *computerv1.CustodySeparateScope) connector.SeparateScope {
	return connector.SeparateScope{TunnelID: s.GetTunnelId(), AppName: s.GetAppName(), ConnectorGeneration: s.GetConnectorGeneration(),
		ComputerGeneration: s.GetComputerGeneration(), RuntimeGeneration: s.GetRuntimeGeneration(),
		ChallengeSHA256: s.GetChallengeSha256(), BuildID: s.GetBuildId(), WorkspaceID: s.WorkspaceId}
}
