package custody

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Clear withdraws the mark of a check that sent nothing.
func (s *Server) Clear(ctx context.Context, in *computerv1.CustodyClear) (*computerv1.CustodyAnswer, error) {
	result, err := s.custody.Clear(ctx, service.ClearCommand{Scope: scope(in.GetScope()), Separate: in.GetSeparate()})
	if err != nil {
		return nil, err
	}
	return s.answered(ctx, result.Outcome)
}
