package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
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
	// keep is the owner's word that what is saved is what he wants.
	keep bool
	// measured is a change that states what was measured of the Codex host, which
	// its publication carries.
	measured bool
}

func (s *Service) store(ctx context.Context, w writing) Outcome {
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
	if byOwner(ctx) {
		s.announced = nil
		if settings.TakenByChoice(before, candidate) {
			s.announced = &settings.Reduction{Before: before, Lowered: candidate}
		}
	}
	if !w.keep {
		s.record()
	}
	var publisher peer.DocumentPublisher
	// written: the change is saved and published, or said as held.
	written := false
	defer func() {
		s.owe(ctx, publisher, before, candidate)
		if !written && s.lost() {
			s.refrain(ctx, before, candidate)
		}
	}()
	// called: the writer was asked. sent: the file may have been replaced.
	// attempted: that, or a serving call may have taken effect.
	var called, sent, attempted, reading bool
	// held: that withdrawal failed, and is what the answer says.
	var held string
	publish := func(saved *document.Object) error {
		if s.lost() {
			return settings.WriteUnknown
		}
		// The saved document ends what it no longer grants, and the owner's word
		// for it ends everything, also where a Stop keeps it unpublished.
		ended := s.asked
		if w.keep {
			s.asked = settings.Holds{}
		} else {
			if byOwner(ctx) {
				s.asked = s.asked.Rebased(before, saved)
			}
			s.asked = s.asked.After(saved)
		}
		// Any other change leaves the rest withdrawn over the saved document, and
		// owed.
		if publisher == nil || !s.asked.Covered(saved) {
			return nil
		}
		s.serving()
		err := s.publishing(ctx, publisher, saved)
		if err != nil && !s.unwritten(err) && s.deps.Delivery {
			s.distrust(err)
			if w.keep {
				s.asked = ended
			}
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
		changed, err := s.moves(ctx, before, candidate, original, w.measured)
		if err != nil {
			return err
		}
		// unrecorded lets the write through, unpublished, over the withdrawal
		// that failed with err.
		unrecorded := func() {
			s.mu.lock()
			s.heldBack = true
			s.mu.unlock()
			held = codeHeld
			if errors.Is(err, errServed) {
				// The old access may be served: a failure from here on does not
				// read as one that changed nothing.
				held, attempted = codeServed, true
			} else {
				s.withdrawn = true
			}
			publisher = nil
		}
		if (changed || s.confirms(ctx)) && s.authority != nil {
			// A withdrawal that failed is not asked again.
			calling := s.doubted == nil
			if err = s.doubted; calling {
				publisher, err = s.withdraw(ctx)
			}
			switch {
			case err == nil:
				s.withdrawn = true
			case refusedByStop(err):
				// Nothing is served while the Stop restricts, and what this
				// write was to take away stays held after it. Access that is
				// only taken away is saved all the same, unpublished.
				s.keep(ctx, before, candidate)
				if ctx.Value(capability.NothingStopped{}) == nil || !settings.Covers(before, candidate) {
					return err
				}
				publisher = nil
			case settings.OnlyTakes(before, candidate):
				// What only takes away is saved whatever the withdrawal came
				// to, unpublished, and nothing is published before the owner
				// writes again.
				s.doubt(err)
				s.keep(ctx, before, candidate)
				unrecorded()
			case !calling && !changed:
				// Nothing is moved that a publication holds, as when the same
				// reduction is asked again: it is saved, and said as held.
				unrecorded()
			default:
				attempted = calling
				s.doubt(err)
				s.refrain(ctx, before, candidate)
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
	saved := func() Outcome {
		written = true
		if held != "" {
			// Said with every state from here on: only the next engine publishes.
			s.mu.lock()
			s.holding = held
			s.mark()
			s.mu.unlock()
		}
		switch held {
		case codeServed:
			return s.unknown(held)
		case codeHeld:
			return s.outcome(Done, held)
		}
		if publisher == nil {
			s.amend(ctx)
		}
		return s.done()
	}
	if err == nil {
		return saved()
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
	unread, file := false, fallback
	if fallback == nil {
		// What was not sent left the file as it was.
		fallback, unread, file = before, sent, s.inFile()
	}
	if !s.reread(fallback, file, unread) {
		s.lose()
		return failed(codeWriteFailed)
	}
	// A credential settlement only: the fallback read returning exactly the
	// saved document is the proof the first readback would have given. A write
	// that withdrew authority keeps the stricter rule.
	if w.adopt && reading && publisher == nil && reloaded != nil && document.Same(reloaded, candidate) {
		if publish(reloaded) == nil && settle(reloaded) == nil {
			return saved()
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
