package custody

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ClearCommand reports a route that positively stopped before sending.
type ClearCommand struct {
	Scope connector.AppScope
	// Separate leaves a pending mark that is not this attempt's: an earlier
	// check's, or any where this one marked nothing. It still answers whether
	// the settings moved.
	Separate bool
}

// ClearResult is unknown where the pending mark could not be withdrawn.
type ClearResult struct{ Outcome }

// Clear withdraws the pending mark of exactly that attempt.
func (s *Service) Clear(ctx context.Context, command ClearCommand) (*ClearResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	return &ClearResult{s.clear(context.WithoutCancel(ctx), command)}, nil
}

func (s *Service) clear(ctx context.Context, command ClearCommand) Outcome {
	scope := command.Scope
	current := s.deps.Records.Current(ctx)
	if current == nil {
		return s.refused(ctx, codeChanged)
	}
	record, err := settings.Held(current)
	if err != nil || !scope.Current(record) {
		return s.refused(ctx, codeChanged)
	}
	if command.Separate || !record.Connect.OutcomeUnknown {
		return s.done(ctx)
	}
	cleared := s.deps.Records.ClearPending(ctx, connector.PendingExpectation{
		TunnelID: scope.TunnelID, ConnectorGeneration: scope.ConnectorGeneration,
		ComputerGeneration: scope.ComputerGeneration, RuntimeGeneration: scope.RuntimeGeneration,
		ChallengeSHA256: scope.ChallengeSHA256, BuildID: scope.BuildID, WorkspaceID: scope.WorkspaceID,
	})
	if cleared.Status != connector.RecordDone {
		return s.unknown(ctx, codeUnsettled)
	}
	return s.done(ctx)
}
