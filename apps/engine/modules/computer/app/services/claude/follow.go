package claude

import (
	"context"
	"time"
)

type FollowClaudeCommand struct {
	// Background registers the loop before startup returns. Stop joins it.
	Background bool
}

// FollowClaude subscribes before each read. A writer can finish while reconciliation
// waits for the Store, and its signal will still be visible on return.
func (s *Service) FollowClaude(ctx context.Context, cmd FollowClaudeCommand) error {
	s.mu.Lock()
	if s.sealed || s.following != nil {
		s.mu.Unlock()
		return nil
	}
	s.following = make(chan struct{})
	s.mu.Unlock()
	if cmd.Background {
		go s.follow(ctx)
		return nil
	}
	return s.follow(ctx)
}

func (s *Service) follow(ctx context.Context) error {
	defer close(s.following)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ending.Done():
			return nil
		default:
		}
		changed := s.deps.Projection.Changed()
		published := s.deps.Publication.Changed()
		if err := s.reconcile(ctx); err != nil {
			return err
		}
		for s.awaitProof(ctx, changed, published) {
			if err := s.collectProof(ctx); err != nil {
				return err
			}
		}
	}
}

func (s *Service) awaitProof(ctx context.Context, changed, published <-chan struct{}) bool {
	s.mu.Lock()
	pending := s.active != nil && s.active.retiring != nil
	s.mu.Unlock()
	var tick <-chan time.Time
	if pending {
		deadline, stop := s.deps.Timers.Timer(30 * time.Second)
		defer stop()
		tick = deadline
	}
	select {
	case <-ctx.Done():
	case <-s.ending.Done():
	case <-changed:
	case <-published:
	case <-tick:
		return true
	}
	return false
}

// Only collect outstanding proof. Reading the grant again here would replay
// a failed start once its unknown slot finally clears.
func (s *Service) collectProof(ctx context.Context) error {
	s.mu.Lock()
	if s.sealed || s.active == nil || s.active.retiring == nil {
		s.mu.Unlock()
		return nil
	}
	idle := s.worker(ctx)
	s.mu.Unlock()
	return s.wait(ctx, idle)
}
