package custody

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Settle records what the key file holds, at a launch.
func (s *Server) Settle(ctx context.Context, _ *computerv1.CustodySettle) (*computerv1.CustodyAnswer, error) {
	answer, stored := s.custody.Settle(ctx)
	out, err := s.answered(ctx, answer)
	if err != nil {
		return nil, err
	}
	out.Stored = stored
	return out, nil
}
