package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/computer/domain/settings"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// writing is one admitted change on its way to the file.
type writing struct {
	change settings.Change
	fence  repo.DocumentFence
	// fresh is a trusted host check, which the floor does not withdraw.
	fresh  bool
	proven bool
	// settling is the stop of an unknown runtime, which settle alone writes.
	settling bool
	// adopt reports a write as applied when only its first readback failed.
	adopt bool
}

// sourceChanged is a durable document that is no longer the one a credential
// settlement was admitted against. It carries what the check read.
type sourceChanged struct{ durable *document.Object }

func (sourceChanged) Error() string { return "settings file moved on" }

// moves reports that a change moves what is being served: the approval, or what
// running Tasks were given.
func (s *Service) moves(ctx context.Context, before, candidate, original *document.Object) (bool, error) {
	if err := s.unmoved(original); err != nil {
		return false, err
	}
	// Before the authority is attached nothing is served that could be
	// withdrawn.
	if s.authority == nil {
		return false, nil
	}
	same, err := settings.SameApproval(before, candidate)
	if err != nil || !same {
		return !same, err
	}
	// What the authority measured since it last published travels with this write.
	if s.authority.Behind() {
		return true, s.unmoved(original)
	}
	if s.deps.Tasks == nil {
		return false, errTasks
	}
	changed, err := s.deps.Tasks.Changed(ctx, before, candidate)
	if err != nil {
		return false, err
	}
	return changed, s.unmoved(original)
}

// withdraw stops serving the approval and shows that: none is served in any
// state from here on, whether or not a publication follows, and also where the
// call failed, since it may have taken effect.
func (s *Service) withdraw(ctx context.Context) (peer.DocumentPublisher, error) {
	publisher, err := s.authority.Withdraw(ctx)
	s.mu.lock()
	s.mark()
	s.mu.unlock()
	return publisher, err
}

// serving records that a publication is about to be asked: none is owed, and
// the withdrawal before it is used up.
func (s *Service) serving() {
	s.withdrawn, s.asked = false, nil
	s.mu.lock()
	s.owed, s.heldBack = false, false
	s.mu.unlock()
}

// refusedByStop says a pending original Stop is what refused a serving call.
// The refusal names it, so a Stop that is over before the refusal is judged
// changes nothing. The serving authority answers nothing then: nothing is
// served, nothing is in doubt and the document stays as readable as it was.
func refusedByStop(err error) bool {
	return errors.Is(err, journal.ErrStopPending) && failure.Of(err) != failure.Unknown
}

// restricted says an original Stop is pending now, which refuses every serving
// call. Only for what was not asked: a refused call is judged by its refusal.
func (s *Service) restricted(ctx context.Context) bool {
	if s.deps.Stops == nil {
		return false
	}
	restricted, err := s.deps.Stops.StopRestricted(ctx)
	return err == nil && restricted
}

// unwritten says that a Stop begun after the withdrawal had the store refuse the
// publication before writing: the approval stays withdrawn, nothing is in doubt.
func (s *Service) unwritten(err error) bool {
	if !refusedByStop(err) {
		return false
	}
	s.withdrawn = true
	return true
}

// unserved records that a Stop kept a publication from being made: the approval
// is still owed, and what was held back still is. The caller holds the turn.
func (s *Service) unserved(asked []*document.Object) {
	s.asked = asked
	s.mu.lock()
	s.owed = true
	s.mu.unlock()
}

// distrust keeps the failure of a serving call: it may have completed, so it
// is not made again.
func (s *Service) distrust(err error) {
	s.lose()
	s.cut = &cut{err: err}
}

// PublishCommand serves the approval of the document as it stands.
type PublishCommand struct {
	// Takes is given the saved document under the turn and takes what was found
	// of it that no document saves. With it nothing is withdrawn or published:
	// the publication that serves the document is told what it now says more.
	Takes func(saved *document.Object) bool
}

// PublishResult is its answer.
type PublishResult struct{ Outcome }

// Publish withdraws the served approval and publishes the current one: what a
// new host does before anything may use it. A command that takes does neither.
func (s *Service) Publish(ctx context.Context, command PublishCommand) (*PublishResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	if !s.readable() {
		return &PublishResult{s.refused(codeReadFailed)}, nil
	}
	if command.Takes != nil {
		if current := s.current(); current == nil || !command.Takes(current) {
			return &PublishResult{s.refused(codeInvalid)}, nil
		}
		if s.authority != nil && !s.lost() && s.authority.Behind() {
			if s.authority.Amend(ctx, s.floored(s.current())) != nil {
				return &PublishResult{s.refused(codeUnavailable)}, nil
			}
		}
		// A state is shown all the same: what is wanted of the desktop changed.
		s.mu.lock()
		s.mark()
		s.mu.unlock()
		return &PublishResult{s.done()}, nil
	}
	return &PublishResult{s.serve(ctx)}, nil
}

// serve is Publish over a readable document, for a caller that holds the turn.
func (s *Service) serve(ctx context.Context) Outcome {
	current := s.current()
	if current == nil || s.lost() || s.authority == nil {
		return s.refused(codeUnavailable)
	}
	if !s.covered(s.floored(current)) {
		// Held back. While a Stop restricts, that is still what is answered.
		if s.restricted(ctx) {
			return s.refused(codeAuthority)
		}
		return s.refused(codeUnavailable)
	}
	publisher, err := s.withdraw(ctx)
	if refusedByStop(err) {
		s.unserved(s.asked)
		return s.refused(codeAuthority)
	}
	if err == nil {
		asked := s.asked
		s.serving()
		err = publisher.Publish(ctx, s.floored(current))
		if s.unwritten(err) {
			s.unserved(asked)
			return s.refused(codeAuthority)
		}
	}
	if err != nil {
		// A serving call may have taken effect: it is not made again.
		if s.deps.Delivery {
			s.distrust(err)
		}
		return s.unknown(codeUnavailable)
	}
	s.mu.lock()
	s.mark()
	s.mu.unlock()
	return s.done()
}

// commit is the one order of a write: the change, every invalidation, the
// refusal that protects an unknown connector outcome, the withdrawal of a
// moved approval, the replacement, its readback and the publication.
func (s *Service) commit(ctx context.Context, w writing) Outcome {
	original := s.current()
	if original == nil {
		return s.refused(codeUnavailable)
	}
	before := s.floored(original)
	s.mu.lock()
	floor := s.floor
	s.mu.unlock()
	candidate, err := settings.Publication(before, w.change, settings.Write{Floor: floor, Fresh: w.fresh, Proven: w.proven, Settling: w.settling,
		Unstopped: ctx.Value(capability.NothingStopped{}) != nil})
	switch {
	case errors.Is(err, settings.ConnectorUnknown):
		return s.refused(codeUncertain)
	case err != nil:
		return s.refused(codeInvalid)
	}
	var publisher peer.DocumentPublisher
	defer func() { s.owe(publisher, before, candidate) }()
	// called: the writer was asked. sent: the file may have been replaced.
	// attempted: that, or a serving call may have taken effect.
	var called, sent, attempted, reading bool
	// unpublished: the file is saved while a Stop restricts.
	var unpublished bool
	publish := func(saved *document.Object) error {
		if s.lost() {
			return settings.WriteUnknown
		}
		// The owner's write ends what was held before it, also where a Stop
		// keeps it unpublished: what is owed then is this document alone.
		if unpublished && byOwner(ctx) {
			s.asked = []*document.Object{saved}
		}
		// What is held back stays withdrawn over the saved document, and owed,
		// until the owner writes.
		if publisher == nil || !byOwner(ctx) && !s.covered(saved) {
			return nil
		}
		asked := s.asked
		s.serving()
		err := publisher.Publish(ctx, saved)
		switch {
		case err == nil:
		case s.unwritten(err):
			// The owner's write ends what was held back, served or not.
			if !byOwner(ctx) {
				s.asked = asked
			}
		case s.deps.Delivery:
			s.distrust(err)
		}
		return err
	}
	settle := func(saved *document.Object) error {
		if !s.adopt(saved) {
			return settings.WriteUnknown
		}
		return nil
	}
	err = func() error {
		changed, err := s.moves(ctx, before, candidate, original)
		if err != nil {
			return err
		}
		if (changed || s.confirms(ctx)) && s.authority != nil {
			publisher, err = s.withdraw(ctx)
			switch {
			case err == nil:
				s.withdrawn = true
			case refusedByStop(err):
				// Nothing is served while the Stop restricts, and what this
				// write was to take away stays held after it. Access that is
				// only taken away is saved all the same, unpublished.
				s.keep(before, candidate)
				if ctx.Value(capability.NothingStopped{}) == nil || !settings.Covers(before, candidate) {
					return err
				}
				publisher, unpublished = nil, true
			default:
				attempted = true
				if s.deps.Delivery {
					s.distrust(err)
				}
				return err
			}
		}
		if err := s.unmoved(original); err != nil {
			return err
		}
		called = true
		sent, err = s.deps.Documents.Save(candidate, repo.DocumentFence{
			BeforeWrite: func() error {
				if w.fence.BeforeWrite != nil {
					if err := w.fence.BeforeWrite(); err != nil {
						return err
					}
				}
				return s.unmoved(original)
			},
			BeforePublication: func() error {
				if err := s.unmoved(original); err != nil {
					return err
				}
				if w.fence.BeforePublication != nil {
					return w.fence.BeforePublication()
				}
				return nil
			},
		})
		attempted = attempted || sent
		if err != nil {
			return err
		}
		reading = true
		saved, err := s.deps.Documents.Load()
		if err != nil {
			return err
		}
		if saved == nil || !document.Same(saved, candidate) {
			return errReadBack
		}
		reading = false
		if err := publish(saved); err != nil {
			return err
		}
		return settle(saved)
	}()
	if err == nil {
		return s.done()
	}
	failed := func(code string) Outcome {
		if attempted {
			return s.unknown(code)
		}
		return s.refused(code)
	}
	if s.lost() {
		s.lose()
		return failed(codeWriteFailed)
	}
	if !called {
		return failed(codeWriteFailed)
	}
	// The save may have landed before its readback failed: what the file holds
	// is the truth, and the document read before is only a fallback. After a
	// sent save it is only what is shown.
	reloaded, loadErr := s.deps.Documents.Load()
	if loadErr != nil {
		reloaded = nil
	}
	fallback := reloaded
	var moved sourceChanged
	if fallback == nil && errors.As(err, &moved) {
		fallback = moved.durable
	}
	unread := false
	if fallback == nil {
		fallback, unread = before, sent
	}
	if !s.reread(fallback) {
		s.lose()
		return failed(codeWriteFailed)
	}
	s.unread = unread
	// A credential settlement only: the fallback read returning exactly the
	// saved document is the proof the first readback would have given. A write
	// that withdrew authority keeps the stricter rule.
	if w.adopt && reading && publisher == nil && reloaded != nil && document.Same(reloaded, candidate) {
		if publish(reloaded) == nil && settle(reloaded) == nil {
			return s.done()
		}
		if s.lost() {
			s.lose()
		}
		return failed(codeWriteFailed)
	}
	// A fence refusal wrote nothing, and names its reason.
	switch {
	case errors.Is(err, errIncomplete):
		return failed(codeIncomplete)
	case errors.Is(err, errLease):
		return failed(codeLeaseLost)
	}
	return failed(codeWriteFailed)
}
