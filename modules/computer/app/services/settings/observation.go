package settings

import "context"

// The owner also writes on its own: a guarded edit's delivery, a stop and a
// folder check. Whoever shows the document asks for the next state after the
// one it has.

// WatchQuery asks for a state later than After.
type WatchQuery struct{ After uint64 }

// WatchResult is that state.
type WatchResult struct{ SnapshotResult }

// Watch answers the shown state as soon as it is later than the one asked
// about. It answers the current one when the caller's time ends or the owner
// stops watching.
func (s *Service) Watch(ctx context.Context, query WatchQuery) (*WatchResult, error) {
	for {
		s.mu.lock()
		shown, changed := s.shown(), s.changed
		done := s.quiet || shown.Sequence > query.After
		s.mu.unlock()
		if done || ctx.Err() != nil {
			return &WatchResult{*shown}, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
		}
	}
}

// QuiesceCommand ends every wait, for a retiring runtime.
type QuiesceCommand struct{}

// QuiesceResult is its answer.
type QuiesceResult struct{}

// Quiesce releases the waiting calls; later ones answer at once.
func (s *Service) Quiesce(context.Context, QuiesceCommand) (*QuiesceResult, error) {
	s.mu.lock()
	s.quiet = true
	s.mark()
	s.mu.unlock()
	return &QuiesceResult{}, nil
}
