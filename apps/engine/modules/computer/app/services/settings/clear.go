package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ClearCommand acknowledges an undelivered edit of the historical journal.
type ClearCommand struct{ OperationID string }

// ClearResult is its answer.
type ClearResult struct{ Outcome }

// Clear drops the pending record of exactly that operation.
func (s *Service) Clear(ctx context.Context, command ClearCommand) (*ClearResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	if s.lost() {
		return &ClearResult{s.missed(ctx, settings.ClearEdit, s.refused(codeUnavailable))}, nil
	}
	if !s.readable() {
		return &ClearResult{s.refused(codeReadFailed)}, nil
	}
	current := s.current()
	switch {
	case current == nil:
		return &ClearResult{s.refused(codeUnavailable)}, nil
	case !settings.Historical(current, command.OperationID):
		return &ClearResult{s.refused(codeNotPending)}, nil
	}
	outcome := s.commit(ctx, writing{change: settings.ClearEdit})
	s.release(ctx, command.OperationID)
	return &ClearResult{outcome}, nil
}
