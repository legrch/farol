package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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

// SettledQuery asks for the document once no write of it is under way.
type SettledQuery struct{}

// SettledResult is the state behind every write that had the turn when it was
// asked. Settled is false where the turn did not come in time, or a write was
// never read back and the file cannot be read now: the state may predate it.
type SettledResult struct {
	SnapshotResult
	Settled bool
}

// Settled waits for the turn until the caller's time ends and, after a write
// that was never read back, reads the file.
func (s *Service) Settled(ctx context.Context, _ SettledQuery) (*SettledResult, error) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return &SettledResult{}, nil
	}
	defer s.turn.unlock()
	read := s.readable()
	s.mu.lock()
	defer s.mu.unlock()
	return &SettledResult{SnapshotResult: *s.shown(), Settled: read}, nil
}

// NextQuery asks for the state after the one the caller has, or for a settled one.
type NextQuery struct {
	After   uint64
	Settled bool
}

// NextResult is that state.
type NextResult struct {
	SnapshotResult
	// Quiet says that a retiring owner is waited for no longer, and Unsettled that
	// there is no settled state to give by the caller's time. Neither has a state.
	Quiet, Unsettled bool
}

// Next answers the state after the one the caller has, waiting until the caller's
// time ends for a write the owner makes on its own. Asked for a settled state, it
// answers the one behind every change under way.
//
// A window asks for states all the time, so its asking is when an approval that a
// write left unpublished is published again. The answer does not wait for that: what
// comes of it is a later state.
func (s *Service) Next(ctx context.Context, query NextQuery) (*NextResult, error) {
	if query.Settled {
		return s.behindChanges(ctx)
	}
	if _, err := s.StartRestore(ctx, StartRestoreCommand{}); err != nil {
		return nil, err
	}
	shown, err := s.Watch(ctx, WatchQuery{After: query.After})
	if err != nil {
		return nil, err
	}
	if shown.Quiet {
		return &NextResult{Quiet: true}, nil
	}
	return &NextResult{SnapshotResult: shown.SnapshotResult}, nil
}

// behindChanges answers the state no change is still to write. A change of the
// authority works outside the owner's turn, so it is looked for before the read and
// after it.
func (s *Service) behindChanges(ctx context.Context) (*NextResult, error) {
	changing := func() bool { return s.deps.Changing != nil && s.deps.Changing() }
	if changing() {
		return &NextResult{Unsettled: true}, nil
	}
	shown, err := s.Settled(ctx, SettledQuery{})
	if err != nil {
		return nil, err
	}
	if !shown.Settled || changing() {
		return &NextResult{Unsettled: true}, nil
	}
	return &NextResult{SnapshotResult: shown.SnapshotResult}, nil
}
