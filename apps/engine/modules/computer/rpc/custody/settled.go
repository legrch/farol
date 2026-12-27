package custody

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Settle records what the key file holds, at a launch.
func (s *Server) Settle(ctx context.Context, _ *computerv1.CustodySettle) (*computerv1.CustodyAnswer, error) {
	result, err := s.custody.Settle(ctx, service.SettleCommand{})
	if err != nil {
		return nil, err
	}
	out, err := s.answered(ctx, result.Outcome)
	if err != nil {
		return nil, err
	}
	out.Stored = result.Stored
	return out, nil
}
