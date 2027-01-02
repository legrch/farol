package lifecycle

import (
	"context"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Begin runs the core's own start over the launch root. drained is what the core
// knows of the run before it: the host saw it end, and start refuses where no
// recorded retirement proves that. A fresh one first goes past an inherited
// Stop, and keeps every member out from before start creates anything until it
// has returned. The successor of a drained run goes past its Stop once start has
// proven the drain; where the root says otherwise the Stop stays unconfirmed,
// which holds back no start of a core. Any other one just runs. A nil
// Capability is a launch without a state directory, which has no root to pass
// anything in: the start just runs.
//
// A fresh start is the current start's way past an inherited Stop. Old contracts
// are revoked, never replayed or settled; no old Quit or Stop is acknowledged
// and no history is removed. A failure means the new owner must not be used.
// stop, where set, lets go of the original Stop of an earlier run.
func (s *Capability) Begin(ctx context.Context, fresh, drained bool, start func(context.Context) error,
	stop func(context.Context, bool) (bool, error)) error {
	if s == nil || !fresh {
		if err := start(ctx); err != nil {
			return err
		}
		if s != nil && drained {
			_ = s.Inherit(ctx, leaving)
		}
		return nil
	}
	lock, err := s.files.LockLifetime(ctx, repoport.LockLifetimeParams{
		Exclusive: true,
		Wait:      patience,
	})
	if err != nil {
		return lifecycle.Refused(err)
	}
	interrupted, err := s.fresh(ctx, start, stop)
	if err = released(err, lock); err != nil {
		s.with((*lifecycle.State).Stale)
		return err
	}
	s.with(func(*lifecycle.State) { s.interrupted = interrupted })
	return nil
}

// fresh runs with the lifetime held alone.
func (s *Capability) fresh(ctx context.Context, start func(context.Context) error,
	stop func(context.Context, bool) (bool, error)) (bool, error) {
	for _, step := range []func() error{s.settled, s.inactive} {
		if err := step(); err != nil {
			return false, lifecycle.Refused(err)
		}
	}
	s.with((*lifecycle.State).Fresh)
	// Nothing is written until the new owner holds the profile: a core started
	// beside one that lives is refused here and has changed nothing.
	if err := start(ctx); err != nil {
		return false, err
	}
	// Native admission excluded the old owner; keep the members out until the
	// contracts of its run are revoked and its shell markers are preserved. The
	// new owner has started by now, so a failure here proves nothing about it.
	wrote := false
	if err := s.revoke(&wrote); err != nil {
		return false, lifecycle.Doubtful(err)
	}
	if held, err := s.release(ctx, stop); held || err != nil {
		// A held Stop has a shell command that is not proven over. Its marker
		// stays as it is, where it fences every tool; history fences nothing.
		return held, lifecycle.Doubtful(err)
	}
	interrupted, err := s.history.Preserve(ctx)
	return interrupted, lifecycle.Doubtful(err)
}

// release lets go of the original Stop of an earlier run. The lifetime is held
// alone, so no member is left; what remains to prove is its shell commands,
// which is asked before their markers become history.
func (s *Capability) release(ctx context.Context, inherited func(context.Context, bool) (bool, error)) (bool, error) {
	if inherited == nil {
		return false, nil
	}
	fenced, err := s.files.ListFences()
	if err != nil {
		return false, err
	}
	return inherited(ctx, lifecycle.Proven(fenced))
}

// leaving is how long the start of a core waits for a member of a run that
// ended.
const leaving = time.Second
