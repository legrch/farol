package lifecycle

import (
	"context"
	"time"
)

type WaitCommand struct{ Patience time.Duration }

type WaitResult struct{}

// Wait answers once no member lives and no shell command is unproven. It does
// not confirm the Stop: its tunnel may still be running.
func (s *Service) Wait(ctx context.Context, cmd WaitCommand) (*WaitResult, error) {
	if err := s.proven(ctx, cmd.Patience, nil); err != nil {
		return nil, err
	}
	return &WaitResult{}, nil
}
