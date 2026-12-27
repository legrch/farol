package custody

import (
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// call is one method on the wire: every one answers ComputerCustodyAnswer.
func call[Body any](request string, mapping Mapping) invocation.Call[Body, *computerv1.CustodyAnswer] {
	return invocation.Call[Body, *computerv1.CustodyAnswer]{
		Request: request, Response: "ComputerCustodyAnswer", Ended: ended[Body],
		Result: func(out *computerv1.CustodyAnswer) (any, error) { return shown(out, mapping), nil },
	}
}

// shown is an answer as the wire spells it.
func shown(out *computerv1.CustodyAnswer, mapping Mapping) wire.ComputerCustodyAnswer {
	answer := wire.ComputerCustodyAnswer{Status: out.GetStatus(), Code: out.Code, State: mapping.State(out.GetState()), Stored: out.Stored}
	if held := out.GetRecovery(); held != nil {
		answer.Recovery = &wire.ComputerCustodyRecovery{Generation: envelope.Decimal(held.GetGeneration()),
			Revision: envelope.Decimal(held.GetRevision()), TunnelId: held.TunnelId}
	}
	if begun := out.GetBegun(); begun != nil {
		answer.Begun = &wire.ComputerCustodyBegun{Scope: shownScope(begun.GetScope()), Prompt: begun.GetPrompt()}
	}
	if held := out.GetEvidence(); held != nil {
		answer.Evidence = &wire.ComputerCustodyEvidence{RuntimeGeneration: held.GetRuntimeGeneration(),
			ComputerGeneration: envelope.Decimal(held.GetComputerGeneration()), WorkspaceId: held.WorkspaceId,
			ChallengeSha256: held.GetChallengeSha256(), ReceiptSha256: held.GetReceiptSha256()}
	}
	return answer
}

func shownScope(s *computerv1.CustodyScope) wire.ComputerCustodyScope {
	return wire.ComputerCustodyScope{TunnelId: s.GetTunnelId(), ConnectorGeneration: envelope.Decimal(s.GetConnectorGeneration()),
		ComputerGeneration: envelope.Decimal(s.GetComputerGeneration()), RuntimeGeneration: s.GetRuntimeGeneration(),
		ChallengeSha256: s.GetChallengeSha256(), BuildId: s.GetBuildId(), WorkspaceId: s.WorkspaceId, AppName: s.AppName}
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
