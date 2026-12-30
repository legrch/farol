package lifecycle

import (
	"context"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type FreshCommand struct {
	// Inherited releases the original Stop an earlier run left unfinished,
	// where proven, and reports whether one still restricts. It is asked once
	// Admit has returned; nil where none can be.
	Inherited func(ctx context.Context, proven bool) (held bool, err error)
	// Admit starts the new native owner while every member stays excluded.
	Admit func(context.Context) error
	// Patience is how long a member that is just leaving is waited for.
	Patience time.Duration
}

// FreshResult says whether a shell command was ever interrupted.
type FreshResult struct{ Interrupted bool }

// Fresh is the current start's way past an inherited Stop. Old contracts are
// revoked, never replayed or settled; no old Quit or Stop is acknowledged and
// no history is removed. A failure means the new owner must not be used.
func (s *Service) Fresh(ctx context.Context, cmd FreshCommand) (*FreshResult, error) {
	wait := cmd.Patience
	if wait <= 0 {
		wait = patience
	}
	lock, err := s.files.Lock(ctx, true, wait)
	if err != nil {
		return nil, domain.Refused(err)
	}
	interrupted, err := s.fresh(ctx, cmd.Admit, cmd.Inherited)
	if err = released(err, lock); err != nil {
		s.with((*domain.State).Stale)
		return nil, err
	}
	s.with(func(*domain.State) { s.interrupted = interrupted })
	return &FreshResult{Interrupted: interrupted}, nil
}

// fresh runs with the lifetime held alone.
func (s *Service) fresh(
	ctx context.Context, admit func(context.Context) error,
	inherited func(context.Context, bool) (bool, error),
) (bool, error) {
	for _, step := range []func() error{s.settled, s.inactive} {
		if err := step(); err != nil {
			return false, domain.Refused(err)
		}
	}
	s.with((*domain.State).Fresh)
	// Nothing is written until the new owner holds the profile: a core started
	// beside one that lives is refused here and has changed nothing.
	if err := admit(ctx); err != nil {
		return false, err
	}
	// Native admission excluded the old owner; keep the members out until the
	// contracts of its run are revoked and its shell markers are preserved. The
	// new owner has started by now, so a failure here proves nothing about it.
	wrote := false
	if err := s.revoke(&wrote); err != nil {
		return false, domain.Doubtful(err)
	}
	if held, err := s.release(ctx, inherited); held || err != nil {
		// A held Stop has a shell command that is not proven over. Its marker
		// stays as it is, where it fences every tool; history fences nothing.
		return held, domain.Doubtful(err)
	}
	interrupted, err := s.history.Preserve(ctx)
	return interrupted, domain.Doubtful(err)
}

// release lets go of the original Stop of an earlier run. The lifetime is held
// alone, so no member is left; what remains to prove is its shell commands,
// which is asked before their markers become history.
func (s *Service) release(ctx context.Context, inherited func(context.Context, bool) (bool, error)) (bool, error) {
	if inherited == nil {
		return false, nil
	}
	fenced, err := s.files.Fenced()
	if err != nil {
		return false, err
	}
	return inherited(ctx, domain.Proven(fenced))
}
