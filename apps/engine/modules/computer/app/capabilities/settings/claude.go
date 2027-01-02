package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// A cancelled reader can give up its place. An admitted writer keeps the
// turn through adoption so the next reader sees the final projection.
func (s *Capability) enter(ctx context.Context) (leave func()) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return nil
	}
	return func() {
		s.refresh(ctx)
		s.turn.Unlock()
	}
}

// refresh publishes only an adopted document. When a submitted write
// has no readback, Settings holds the old document solely for display.
func (s *Capability) refresh(ctx context.Context) {
	if !s.settled {
		return
	}
	s.mu.Lock()
	held := s.held
	if s.unread {
		held = nil
	}
	retired := s.fenced || s.quiet || s.stopped
	s.mu.Unlock()
	if retired {
		s.deps.Claude.Retire()
		return
	}
	s.deps.Claude.Refresh(ctx, held)
}

// pause withdraws the local projection that candidate would change, before it
// is saved or adopted. The caller holds the turn.
func (s *Capability) pause(ctx context.Context, candidate *document.Object) {
	if s.settled {
		s.deps.Claude.Pause(ctx, candidate)
	}
}
