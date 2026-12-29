package settings

import "context"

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
