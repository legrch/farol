package settings

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/document"
)

// The owner also writes on its own: a guarded edit's delivery, a stop and a
// folder check. Whoever shows the document asks for the next state after the
// one it has.

// WatchQuery asks for a state later than After.
type WatchQuery struct{ After uint64 }

// WatchResult is that state. Quiet says the owner stopped watching: no later
// state will be waited for.
type WatchResult struct {
	SnapshotResult
	Quiet bool
}

// Watch answers the shown state as soon as it is later than the one asked
// about. It answers the current one when the caller's time ends or the owner
// stops watching.
func (s *Service) Watch(ctx context.Context, query WatchQuery) (*WatchResult, error) {
	for {
		s.mu.lock()
		shown, changed, quiet := s.shown(), s.changed, s.quiet
		s.mu.unlock()
		if quiet || shown.Sequence > query.After || ctx.Err() != nil {
			return &WatchResult{SnapshotResult: *shown, Quiet: quiet}, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
		}
	}
}

// RereadQuery asks for the document as the file holds it now, read anew.
type RereadQuery struct{}

// RereadResult is that document, nil where the file could not be read.
type RereadResult struct{ Document *document.Object }

// Reread settles what a write of unknown outcome left in the file. It writes
// and publishes nothing.
func (s *Service) Reread(context.Context, RereadQuery) (*RereadResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	if s.lost() || !s.again() {
		return &RereadResult{}, nil
	}
	s.mu.lock()
	defer s.mu.unlock()
	return &RereadResult{s.shown().Document}, nil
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
