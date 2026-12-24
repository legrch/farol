package lifecycle

import (
	"context"
	"time"

	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
)

type StopCommand struct{}

type StopResult struct{ Revision Revision }

// Stop closes admission: no process joins from here on. It waits for no lock,
// so it wins over a preparation that is waiting for one.
func (s *Service) Stop(context.Context, StopCommand) (*StopResult, error) {
	revision := Revision{Lifetime: s.id}
	s.with(func(state *domain.State) {
		state.Stop()
		revision.Stop = state.Stops()
	})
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
	return &StopResult{Revision: revision}, nil
}

type HoldResumeCommand struct{}

// HoldResumeResult says whether this hold made the mark.
type HoldResumeResult struct{ Made bool }

// HoldResume records that Farol connects nothing by itself. It is durable when
// it returns and outlives this owner.
func (s *Service) HoldResume(context.Context, HoldResumeCommand) (*HoldResumeResult, error) {
	if err := s.files.Ensure(); err != nil {
		return nil, domain.Refused(err)
	}
	made, err := s.files.Mark(domain.ResumeHeld)
	if err != nil {
		return nil, domain.Refused(err)
	}
	return &HoldResumeResult{Made: made}, nil
}

type ReleaseResumeCommand struct{}

type ReleaseResumeResult struct{}

// ReleaseResume removes that record, where there is one, also one that cannot be
// read: nothing else would ever end it. Its asker knows that it may go.
func (s *Service) ReleaseResume(context.Context, ReleaseResumeCommand) (*ReleaseResumeResult, error) {
	there, err := s.files.Marker(domain.ResumeHeld)
	if there || err != nil {
		err = s.files.Unmark(domain.ResumeHeld)
	}
	if err != nil {
		return nil, domain.Refused(err)
	}
	return &ReleaseResumeResult{}, nil
}

type ResumeHeldQuery struct{}

type ResumeHeldResult struct{ Held bool }

// ResumeHeld reports whether the mark stands.
func (s *Service) ResumeHeld(context.Context, ResumeHeldQuery) (*ResumeHeldResult, error) {
	there, err := s.files.Marker(domain.ResumeHeld)
	if err != nil {
		return nil, domain.Refused(err)
	}
	return &ResumeHeldResult{Held: there}, nil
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

// ProofResult is the current revision of this owner, and the acknowledgement of
// its newest Stop if it has one: a marker, a restart or an older Stop cannot
// make one.
type ProofResult struct {
	Revision Revision
	Proof    *Proof
}

// Proof names the owner's lifetime and the Stop and preparation it proved.
type Proof struct {
	Lifetime          string
	Stop, Preparation int
}

// Proof only observes: it reads no marker, and neither stops nor confirms
// again.
func (s *Service) Proof(context.Context, ProofQuery) (*ProofResult, error) {
	result := &ProofResult{}
	s.with(func(state *domain.State) {
		result.Revision = Revision{Lifetime: s.id, Stop: state.Stops()}
		if confirmed, ok := state.Proof(); ok {
			result.Proof = &Proof{Lifetime: s.id, Stop: confirmed.Stop, Preparation: confirmed.Preparation}
		}
	})
	return result, nil
}

// proven runs a check of a standing Stop with every member excluded: the
// exclusive lock is the proof that none lives.
func (s *Service) proven(ctx context.Context, wait time.Duration, current func() error) (err error) {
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
	if current != nil {
		// A confirmation also revokes, unless something newer arrived during
		// the wait.
		steps = append(steps, current, func() error { return s.revoke(&wrote) })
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
	if err := s.proven(ctx, cmd.Patience, nil); err != nil {
		return nil, err
	}
	return &WaitResult{}, nil
}

type ConfirmCommand struct {
	Seen     Revision
	Patience time.Duration
}

type ConfirmResult struct{}

// Confirm is the final proof, after the tunnel parent has stopped: it revokes
// the launch and records that this Stop is over. One asked under an older
// revision, or a newer Stop or preparation during the proof, leaves it
// unconfirmed.
func (s *Service) Confirm(ctx context.Context, cmd ConfirmCommand) (*ConfirmResult, error) {
	var seen domain.Confirmed
	err := error(domain.ErrStop)
	if cmd.Seen.Lifetime == s.id {
		s.with(func(state *domain.State) { seen, err = state.Confirming(cmd.Seen.Stop) })
	}
	if err != nil {
		return nil, err
	}
	current := func() (changed error) {
		s.with(func(state *domain.State) {
			if state.Observed() != seen {
				changed = domain.ErrStop
			}
		})
		return changed
	}
	if err := s.proven(ctx, cmd.Patience, current); err != nil {
		return nil, err
	}
	s.with(func(state *domain.State) { err = state.Confirm(seen) })
	if err != nil {
		return nil, err
	}
	return &ConfirmResult{}, nil
}

// InheritCommand is asked by the successor of a run whose drain was proven, and
// before anybody can stop anything here.
type InheritCommand struct {
	// Patience is how long a member that is just leaving is waited for.
	Patience time.Duration
}

type InheritResult struct{}

// Inherit passes the Stop which that run left. Its end is known once every
// member is excluded and no shell command is unproven, as for a Stop of this
// owner's own. It writes nothing and acknowledges nothing. Where it is refused
// the Stop stays unconfirmed.
func (s *Service) Inherit(ctx context.Context, cmd InheritCommand) (*InheritResult, error) {
	if err := s.proven(ctx, cmd.Patience, nil); err != nil {
		return nil, err
	}
	err := error(domain.ErrStop)
	s.with(func(state *domain.State) {
		if state.Stops() == 0 {
			state.Fresh()
			err = nil
		}
	})
	if err != nil {
		return nil, err
	}
	return &InheritResult{}, nil
}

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
