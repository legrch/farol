package settings

import "context"

// Awaited is a state that was waited for.
type Awaited struct {
	Shown
	// Quiet says that a retiring owner is waited for no longer, and Unsettled that
	// there is no settled state to give by the caller's time. Neither has a state.
	Quiet     bool
	Unsettled bool
}

// Next answers the state after the one the caller has, waiting until the caller's
// time ends for a write the owner makes on its own. Asked for a settled state, it
// answers the one behind every change under way.
//
// A window asks for states all the time, so its asking is when an approval that a
// write left unpublished is published again. The answer does not wait for that: what
// comes of it is a later state.
func (s *Capability) Next(ctx context.Context, after uint64, settled bool) *Awaited {
	if settled {
		return s.behindChanges(ctx)
	}
	s.StartRestore(ctx)
	shown := s.Watch(ctx, after)
	if shown.Quiet {
		return &Awaited{Quiet: true}
	}
	return &Awaited{Shown: shown.Shown}
}

// behindChanges answers the state no change is still to write. A change of the
// authority works outside the owner's turn, so it is looked for before the read and
// after it.
func (s *Capability) behindChanges(ctx context.Context) *Awaited {
	changing := func() bool { return s.deps.Reservation != nil && s.deps.Reservation.Changing() }
	if changing() {
		return &Awaited{Unsettled: true}
	}
	shown := s.Settled(ctx)
	if !shown.Settled || changing() {
		return &Awaited{Unsettled: true}
	}
	return &Awaited{Shown: shown.Shown}
}
