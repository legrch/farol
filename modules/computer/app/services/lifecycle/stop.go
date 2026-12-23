package lifecycle

import (
	"context"
	"time"

	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
)

type StopCommand struct{}

type StopResult struct{}

// Stop closes admission: no process joins from here on. It waits for no lock,
// so it wins over a preparation that is waiting for one.
func (s *Service) Stop(context.Context, StopCommand) (*StopResult, error) {
	s.with((*domain.State).Stop)
	if err := s.files.Ensure(); err != nil {
		return nil, domain.Refused(err)
	}
	if _, err := s.files.Mark(domain.Stopping); err != nil {
		return nil, domain.Refused(err)
	}
	s.turn <- struct{}{}
	close(s.stopped)
	s.stopped = make(chan struct{})
	<-s.turn
	return &StopResult{}, nil
}

type ObserveQuery struct{}

// ObserveResult is what the markers and this owner say now. Unconfirmed is a
// standing Stop that this owner has neither proven nor passed by a fresh start.
// Raised is closed by this owner's next Stop. Another owner's Stop is only its
// marker, so a reader that waits looks again as well.
type ObserveResult struct {
	Stopping, Unconfirmed, Interrupted bool
	Raised                             <-chan struct{}
}

// Observe reads and changes nothing.
func (s *Service) Observe(context.Context, ObserveQuery) (*ObserveResult, error) {
	// Taken before the marker is read, so that no Stop falls between.
	s.turn <- struct{}{}
	raised := s.stopped
	<-s.turn
	stopping, err := s.files.Marker(domain.Stopping)
	if err != nil {
		return nil, domain.Refused(err)
	}
	result := &ObserveResult{Stopping: stopping, Raised: raised}
	s.with(func(state *domain.State) {
		result.Unconfirmed = state.Unconfirmed(stopping)
		result.Interrupted = s.interrupted
	})
	return result, nil
}

type ProofQuery struct{}

// ProofResult is the acknowledgement of this owner's newest Stop, or nothing: a
// marker, a restart or an older Stop cannot make one.
type ProofResult struct{ Proof *Proof }

// Proof names the owner's lifetime and the Stop and preparation it proved.
type Proof struct {
	Lifetime          string
	Stop, Preparation int
}

// Proof only observes: it neither stops nor confirms again.
func (s *Service) Proof(context.Context, ProofQuery) (*ProofResult, error) {
	result := &ProofResult{}
	s.with(func(state *domain.State) {
		if confirmed, ok := state.Proof(); ok {
			result.Proof = &Proof{Lifetime: s.id, Stop: confirmed.Stop, Preparation: confirmed.Preparation}
		}
	})
	return result, nil
}

// proven runs a check of a standing Stop with every member excluded: the
// exclusive lock is the proof that none lives.
func (s *Service) proven(ctx context.Context, wait time.Duration, revoke bool) (err error) {
	if wait <= 0 {
		wait = patience
	}
	lock, err := s.files.Lock(ctx, true, wait)
	if err != nil {
		return domain.Refused(err)
	}
	wrote := false
	defer func() { err = released(err, lock) }()
	steps := []func() error{s.settled, s.marked}
	if revoke {
		steps = append(steps, func() error { return s.revoke(&wrote) })
	}
	for _, step := range append(steps, s.inactive, s.clean) {
		if err := step(); err != nil {
			return outcome(err, wrote)
		}
	}
	return nil
}

type WaitCommand struct{ Patience time.Duration }

type WaitResult struct{}

// Wait answers once no member lives and no shell command is unproven. It does
// not confirm the Stop: its tunnel may still be running.
func (s *Service) Wait(ctx context.Context, cmd WaitCommand) (*WaitResult, error) {
	if err := s.proven(ctx, cmd.Patience, false); err != nil {
		return nil, err
	}
	return &WaitResult{}, nil
}

type ConfirmCommand struct{ Patience time.Duration }

type ConfirmResult struct{}

// Confirm is the final proof, after the tunnel parent has stopped: it revokes
// the launch and records that this Stop is over. A newer Stop or preparation
// during the proof leaves it unconfirmed.
func (s *Service) Confirm(ctx context.Context, cmd ConfirmCommand) (*ConfirmResult, error) {
	var seen domain.Confirmed
	s.with(func(state *domain.State) { seen = state.Observed() })
	if err := s.proven(ctx, cmd.Patience, true); err != nil {
		return nil, err
	}
	var err error
	s.with(func(state *domain.State) { err = state.Confirm(seen) })
	if err != nil {
		return nil, err
	}
	return &ConfirmResult{}, nil
}

type FreshCommand struct {
	// Admit starts the new native owner while every member stays excluded.
	Admit func(context.Context) error
}

// FreshResult says whether a shell command was ever interrupted.
type FreshResult struct{ Interrupted bool }

// Fresh is the current start's way past an inherited Stop. Old contracts are
// revoked, never replayed or settled; no old Quit or Stop is acknowledged and
// no history is removed. A failure means the new owner must not be used.
func (s *Service) Fresh(ctx context.Context, cmd FreshCommand) (*FreshResult, error) {
	lock, err := s.files.Lock(ctx, true, 0)
	if err != nil {
		return nil, domain.Refused(err)
	}
	interrupted, err := s.fresh(ctx, cmd.Admit)
	if err = released(err, lock); err != nil {
		s.with((*domain.State).Stale)
		return nil, err
	}
	s.with(func(*domain.State) { s.interrupted = interrupted })
	return &FreshResult{Interrupted: interrupted}, nil
}

// fresh runs with the lifetime held alone.
func (s *Service) fresh(ctx context.Context, admit func(context.Context) error) (bool, error) {
	wrote := false
	for _, step := range []func() error{s.settled, s.inactive, func() error { return s.revoke(&wrote) }} {
		if err := step(); err != nil {
			return false, outcome(err, wrote)
		}
	}
	s.with((*domain.State).Fresh)
	if err := admit(ctx); err != nil {
		if wrote {
			return false, domain.Doubtful(err)
		}
		return false, err
	}
	// Native admission excluded the old owner; keep the members out until its
	// shell markers are preserved. The new owner has started by now, so a
	// failure here proves nothing about it.
	interrupted, err := s.history.Preserve(ctx)
	return interrupted, domain.Doubtful(err)
}
