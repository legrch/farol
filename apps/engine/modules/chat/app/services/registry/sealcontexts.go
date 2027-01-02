package registry

import (
	"context"
)

type SealContextsCommand struct{}

// SealContexts takes no further recovery or removal, ends the waits of those
// under way and joins them. It is safe to repeat.
func (s *Service) SealContexts(ctx context.Context, _ SealContextsCommand) error {
	if s == nil {
		return nil
	}
	return s.contexts.seal(ctx)
}

func (w *contextWork) seal(ctx context.Context) error {
	w.held <- struct{}{}
	if !w.sealed {
		w.sealed = true
		for _, cancel := range w.running {
			cancel()
		}
		if len(w.running) == 0 {
			close(w.idle)
		}
	}
	<-w.held
	select {
	case <-w.idle:
		return nil
	case <-ctx.Done():
		return errContextsOpen
	}
}
