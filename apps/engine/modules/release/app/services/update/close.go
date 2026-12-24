package update

import (
	"context"
	"errors"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type CloseCommand struct{}
type CloseResult struct{}

// Close stops new work and waits until the rules report the updater drained and
// the timer owner has returned. Every call starts the close, also one whose
// caller already gave up.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	call, done, err := s.start(rules.Command{Kind: rules.Close})
	if err != nil {
		return nil, err
	}
	_, err = s.await(ctx, call, done)
	if err != nil && !errors.Is(err, ErrUnconfirmed) {
		return nil, err
	}
	// Drained: no bounded effect is left and none can be issued again.
	s.gate.Lock()
	watching := s.watching
	s.gate.Unlock()
	if watching != nil {
		select {
		case <-watching:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	return &CloseResult{}, nil
}
