package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/settings"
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
	s.withdrawn = false
	s.mu.lock()
	s.owed = false
	s.mu.unlock()
}

// distrust keeps the failure of a serving call: it may have completed, so it
// is not made again.
func (s *Service) distrust(err error) {
	s.lose()
	s.cut = &cut{err: err}
}

// PublishCommand serves the approval of the document as it stands.
type PublishCommand struct{}

// PublishResult is its answer.
type PublishResult struct{ Outcome }

// Publish withdraws the served approval and publishes the current one: what a
// new host does before anything may use it.
func (s *Service) Publish(ctx context.Context, _ PublishCommand) (*PublishResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	if !s.readable() {
		return &PublishResult{s.refused(codeReadFailed)}, nil
	}
	return &PublishResult{s.serve(ctx)}, nil
}

// serve is Publish over a readable document, for a caller that holds the turn.
func (s *Service) serve(ctx context.Context) Outcome {
	current := s.current()
	if current == nil || s.lost() || s.authority == nil {
		return s.refused(codeUnavailable)
	}
	publisher, err := s.withdraw(ctx)
	if err == nil {
		s.serving()
		err = publisher.Publish(ctx, s.floored(current))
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

// RestoreCommand publishes the approval that a write left unpublished. Hold
// takes the authority for the call without waiting for it, and answers false
// while a change or a stop holds it.
type RestoreCommand struct {
	Hold func(context.Context) (release func(), ok bool)
}

// RestoreResult is its answer: done where nothing is owed.
type RestoreResult struct{ Outcome }

// owe records that a write withdrew the approval and published none, whatever
// ended it: the next reading of the file publishes it (Restore). A publication
// that was asked used the withdrawal up, a withdrawal that failed gave no
// publisher, and a lost writer publishes nothing. The caller holds the turn.
func (s *Service) owe(publisher peer.DocumentPublisher) {
	if publisher == nil || !s.withdrawn {
		return
	}
	s.mu.lock()
	s.owed = true
	s.mu.unlock()
}

// owes reports an owed publication that may still be made.
func (s *Service) owes() bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.owed && !s.fenced && !s.quiet
}

// Restore reads the document again after a write that left the approval
// unpublished and publishes what that reading shows. Nothing is served or
// written before the file was read, and where nothing is owed nothing is asked.
func (s *Service) Restore(ctx context.Context, command RestoreCommand) (*RestoreResult, error) {
	if !s.owes() {
		return &RestoreResult{s.done()}, nil
	}
	if command.Hold == nil {
		return &RestoreResult{s.refused(codeAuthority)}, nil
	}
	// The authority is taken before the turn, as every change takes them.
	release, held := command.Hold(ctx)
	if !held {
		return &RestoreResult{s.refused(codeAuthority)}, nil
	}
	defer release()
	s.turn.lock()
	defer s.turn.unlock()
	// Another publication may have been made while the turn was waited for.
	if !s.owes() {
		return &RestoreResult{s.done()}, nil
	}
	saved, err := s.deps.Documents.Load()
	if err != nil || saved == nil {
		return &RestoreResult{s.refused(codeReadFailed)}, nil
	}
	// A publication that the volume does not take ends publishing until a
	// restart, so none is tried then: it stays owed, and nothing is adopted.
	if s.deps.Documents.Room() != nil {
		return &RestoreResult{s.refused(codeWriteFailed)}, nil
	}
	if !s.reread(saved) {
		return &RestoreResult{s.refused(codeReadFailed)}, nil
	}
	// One attempt: whatever becomes of it is not owed, so no asking repeats it.
	s.mu.lock()
	s.owed = false
	s.mu.unlock()
	// A serving call that ends with its caller reads as a failed one, which is
	// never made again: it has its own limit instead.
	bounded, done := s.deps.WithTimeout(context.WithoutCancel(ctx), withdrawalLimit)
	defer done()
	return &RestoreResult{s.serve(bounded)}, nil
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
	candidate, err := settings.Publication(before, w.change, settings.Write{Floor: floor, Fresh: w.fresh, Proven: w.proven, Settling: w.settling})
	switch {
	case errors.Is(err, settings.ConnectorUnknown):
		return s.refused(codeUncertain)
	case err != nil:
		return s.refused(codeInvalid)
	}
	var publisher peer.DocumentPublisher
	defer func() { s.owe(publisher) }()
	// called: the writer was asked. sent: the file may have been replaced.
	// attempted: that, or a serving call may have taken effect.
	var called, sent, attempted, reading bool
	publish := func(saved *document.Object) error {
		if s.lost() {
			return settings.WriteUnknown
		}
		if publisher == nil {
			return nil
		}
		s.serving()
		err := publisher.Publish(ctx, saved)
		if err != nil && s.deps.Delivery {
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
		if changed && s.authority != nil {
			if publisher, err = s.withdraw(ctx); err != nil {
				attempted = true
				if s.deps.Delivery {
					s.distrust(err)
				}
				return err
			}
			s.withdrawn = true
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
