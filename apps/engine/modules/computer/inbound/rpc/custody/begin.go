package custody

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Begin says what a check is over and what it may send. Only a done one has
// either.
func (s *Server) Begin(ctx context.Context, in *computerv1.CustodyBegin) (*computerv1.CustodyAnswer, error) {
	var query service.BeginQuery
	if asked := in.GetScope(); asked != nil {
		held := scope(asked)
		query.Scope = &held
	}
	if asked := in.GetSeparate(); asked != nil {
		held := separateScope(asked)
		query.Separate = &held
	}
	result, err := s.custody.Begin(ctx, query)
	if err != nil {
		return nil, err
	}
	out, err := s.answered(ctx, result.Outcome)
	if err != nil {
		return nil, err
	}
	if result.Status == service.Done {
		over := result.Scope
		out.Begun = &computerv1.CustodyBegun{Prompt: result.Prompt, Scope: &computerv1.CustodyScope{TunnelId: over.TunnelID,
			ConnectorGeneration: over.ConnectorGeneration, ComputerGeneration: over.ComputerGeneration,
			RuntimeGeneration: over.RuntimeGeneration, ChallengeSha256: over.ChallengeSHA256, BuildId: over.BuildID,
			WorkspaceId: over.WorkspaceID, AppName: &over.AppName}}
	}
	return out, nil
}
