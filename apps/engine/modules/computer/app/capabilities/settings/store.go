package settings

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// writing is one admitted change on its way to the file.
type writing struct {
	change settings.Change
	fence  repoport.DocumentFence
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

// saving is one change on its way to the file, from the withdrawal of what is
// served to the publication of what was saved. The caller of store holds the turn
// for all of it.
type saving struct {
	s   *Capability
	ctx context.Context
	w   writing
	// original is the document as it is held, before is it as the floor leaves
	// it, and candidate is what the change makes of before.
	original  *document.Object
	before    *document.Object
	candidate *document.Object
	publisher peerport.DocumentPublisher
	// written: the change is saved and published, or said as held.
	written bool
	// called: the writer was asked. sent: the file may have been replaced.
	// attempted: that, or a serving call may have taken effect.
	called    bool
	sent      bool
	attempted bool
	reading   bool
	// held: that withdrawal failed, and is what the answer says.
	held string
}

func (s *Capability) store(ctx context.Context, w writing) Outcome {
	original := s.current()
	if original == nil {
		return s.refused(codeUnavailable)
	}
	before := s.floored(original)
	s.mu.Lock()
	floor := s.floor
	s.mu.Unlock()
	candidate, err := settings.Publication(before, w.change, settings.Write{
		Floor:     floor,
		Fresh:     w.fresh,
		Proven:    w.proven,
		Settling:  w.settling,
		Unstopped: ctx.Value(capabilityport.NothingStopped{}) != nil,
	})
	switch {
	case errors.Is(err, domain.ErrSettingsConnectorUnknown):
		return s.refused(codeUncertain)
	case err != nil:
		return s.refused(codeInvalid)
	}
	if byOwner(ctx) {
		s.announced = nil
		if reduction.TakenByChoice(before, candidate) {
			s.announced = &reduction.Reduction{
				Before:  before,
				Lowered: candidate,
			}
		}
	}
	if !w.keep {
		s.record()
	}
	one := &saving{
		s:         s,
		ctx:       ctx,
		w:         w,
		original:  original,
		before:    before,
		candidate: candidate,
	}
	defer one.end()
	return one.answer(one.run())
}

// end owes what the write withdrew and did not publish, and holds what a change
// of the owner was to take away where the writer was lost.
func (one *saving) end() {
	s, ctx := one.s, one.ctx
	s.owe(ctx, one.publisher, one.before, one.candidate)
	if !one.written && s.lost() {
		s.refrain(ctx, one.before, one.candidate)
	}
}

// run makes the write: what it moves, the withdrawal, the save, its readback, the
// publication and the adoption.
func (one *saving) run() error {
	s, ctx := one.s, one.ctx
	changed, err := s.moves(ctx, one.before, one.candidate, one.original, one.w.measured)
	if err != nil {
		return err
	}
	s.pauseClaude(ctx, one.candidate)
	if (changed || s.confirms(ctx)) && s.authority != nil {
		if err := one.withdraw(changed); err != nil {
			return err
		}
	}
	if err := s.unmoved(one.original); err != nil {
		return err
	}
	one.called = true
	one.sent, err = s.deps.Documents.SaveDocument(repoport.SaveDocumentParams{
		Document: one.candidate,
		Fence:    one.fence(),
	})
	one.attempted = one.attempted || one.sent
	if err != nil {
		return err
	}
	one.reading = true
	saved, err := s.deps.Documents.LoadDocument()
	if err != nil {
		return err
	}
	if saved == nil || !document.Same(saved, one.candidate) {
		return errReadBack
	}
	one.reading = false
	if err := one.publish(saved); err != nil {
		return err
	}
	return one.settle(saved)
}

// withdraw stops serving what the write moves. It answers an error only where
// the write ends there; changed says that it moves what a publication holds.
func (one *saving) withdraw(changed bool) error {
	s, ctx := one.s, one.ctx
	// A withdrawal that failed is not asked again.
	calling := s.doubted == nil
	err := s.doubted
	if calling {
		one.publisher, err = s.withdraw(ctx)
	}
	switch {
	case err == nil:
		s.withdrawn = true
	case refusedByStop(err):
		// Nothing is served while the Stop restricts, and what this
		// write was to take away stays held after it. Access that is
		// only taken away is saved all the same, unpublished.
		s.keep(ctx, one.before, one.candidate)
		if ctx.Value(capabilityport.NothingStopped{}) == nil || !settings.Covers(one.before, one.candidate) {
			return err
		}
		one.publisher = nil
	case reduction.OnlyTakes(one.before, one.candidate):
		// What only takes away is saved whatever the withdrawal came
		// to, unpublished, and nothing is published before the owner
		// writes again.
		s.doubt(err)
		s.keep(ctx, one.before, one.candidate)
		one.unrecorded(err)
	case !calling && !changed:
		// Nothing is moved that a publication holds, as when the same
		// reduction is asked again: it is saved, and said as held.
		one.unrecorded(err)
	default:
		one.attempted = calling
		s.doubt(err)
		s.refrain(ctx, one.before, one.candidate)
		return err
	}
	return nil
}

// unrecorded lets the write through, unpublished, over the withdrawal
// that failed with failure.
func (one *saving) unrecorded(failure error) {
	s := one.s
	s.mu.Lock()
	s.heldBack = true
	s.mu.Unlock()
	one.held = codeHeld
	if errors.Is(failure, errServed) {
		// The old access may be served: a failure from here on does not
		// read as one that changed nothing.
		one.held, one.attempted = codeServed, true
	} else {
		s.withdrawn = true
	}
	one.publisher = nil
}

// fence is what the file asks about while it is saved.
func (one *saving) fence() repoport.DocumentFence {
	s, w, original := one.s, one.w, one.original
	return repoport.DocumentFence{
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
	}
}

func (one *saving) publish(saved *document.Object) error {
	s, ctx, w := one.s, one.ctx, one.w
	if s.lost() {
		return domain.ErrSettingsWriteUnknown
	}
	// The saved document ends what it no longer grants, and the owner's word
	// for it ends everything, also where a Stop keeps it unpublished.
	ended := s.asked
	if w.keep {
		s.asked = reduction.Holds{}
	} else {
		if byOwner(ctx) {
			s.asked = s.asked.Rebased(one.before, saved)
		}
		s.asked = s.asked.After(saved)
	}
	// Any other change leaves the rest withdrawn over the saved document, and
	// owed.
	if one.publisher == nil || !s.asked.Covered(saved) {
		return nil
	}
	s.serving()
	err := s.publishing(ctx, one.publisher, saved)
	if err != nil && !s.unwritten(err) && s.deps.Delivery {
		s.distrust(err)
		if w.keep {
			s.asked = ended
		}
	}
	return err
}

// settle adopts the saved document.
func (one *saving) settle(saved *document.Object) error {
	if !one.s.adopt(saved) {
		return domain.ErrSettingsWriteUnknown
	}
	return nil
}
