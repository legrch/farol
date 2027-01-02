package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Left is what the desktop's call for a publication carries of what was left open.
type Left struct {
	// Withheld says that the engine before this one withheld a change which nobody
	// can name, and Unanswered are the owner's changes it gave no answer to.
	Withheld   bool
	Unanswered []request.Asked
	Operations []request.Operation
	Barrier    *request.Barrier
}

// Published is the answer to a publication.
type Published struct {
	Outcome
	Settled  []string
	Overflow bool
}

// Publish withdraws the served approval and publishes the current one: what a
// new host does before anything may use it. Whatever becomes of that, it has the
// chosen Codex checked beside the caller where this engine did not yet.
//
// What was left open is withheld before anything that can refuse the publication:
// a later one is made without it.
func (s *Capability) Publish(ctx context.Context, left Left) *Published {
	defer s.startProbe(ctx)
	changes, unknown := request.Left(left.Operations, left.Barrier, left.Unanswered, left.Withheld)
	if unknown || len(changes) > 0 {
		s.Withhold(ctx, changes, unknown)
	}
	// Only a publication withdraws what a connector that runs is bound to.
	if s.deps.Reservation != nil {
		held := s.deps.Reservation.HoldPublication(ctx)
		if held.Release == nil {
			return &Published{Outcome: s.refused(held.Refused)}
		}
		defer held.Release()
	}
	defer s.enter(context.WithoutCancel(ctx))()
	if !s.readable(ctx) {
		return &Published{Outcome: s.refused(codeReadFailed)}
	}
	result := &Published{Outcome: s.judged(s.serve(ctx))}
	if result.Status == Done {
		for _, op := range left.Operations {
			result.Settled = append(result.Settled, op.ID)
		}
		result.Overflow = left.Withheld || left.Barrier != nil
	}
	return result
}

// serve is Publish over a readable document, for a caller that holds the turn.
func (s *Capability) serve(ctx context.Context) Outcome {
	current := s.current()
	if current == nil || s.lost() || s.doubted != nil || s.authority == nil {
		return s.refused(codeUnavailable)
	}
	if !s.asked.Covered(s.floored(current)) {
		// Held back. While a Stop restricts, that is still what is answered.
		if s.restricted(ctx) {
			return s.refused(codeAuthority)
		}
		switch err := s.unpublish(ctx); {
		case refusedByStop(err):
			return s.refused(codeAuthority)
		case err != nil:
			return s.unknown(codeUnavailable)
		}
		return s.refused(codeUnavailable)
	}
	publisher, err := s.withdraw(ctx)
	if refusedByStop(err) {
		s.unserved()
		return s.refused(codeAuthority)
	}
	if err == nil {
		s.serving()
		err = s.publishing(ctx, publisher, s.floored(current))
		if s.unwritten(err) {
			s.unserved()
			return s.refused(codeAuthority)
		}
	}
	if err != nil {
		// A serving call may have taken effect: it is not made again. A failed
		// publication fences the writer too, as it may serve.
		switch {
		case publisher == nil:
			s.doubt(err)
		case s.deps.Delivery:
			s.distrust(err)
		}
		return s.unknown(codeUnavailable)
	}
	s.mu.Lock()
	s.mark()
	s.mu.Unlock()
	return s.done()
}

// unpublish withdraws what is published over a document that is held back, and
// may be there from before it was. A Stop that restricts refuses the call after
// the engine has ended the publication for itself; the next publication or change
// after that Stop asks it again, a restore does not. The caller holds the turn and
// has found no withdrawal in doubt.
func (s *Capability) unpublish(ctx context.Context) error {
	if !s.inherited || s.withdrawn {
		return nil
	}
	_, err := s.withdraw(ctx)
	switch {
	case err == nil:
		s.withdrawn = true
	case !refusedByStop(err):
		s.doubt(err)
	}
	return err
}

// commit is the one order of a write: the change, every invalidation, the
// refusal that protects an unknown connector outcome, the withdrawal of a
// moved approval, the replacement, its readback and the publication.
//
// What the owner takes away is marked on disk before all of that. The mark goes
// once the change is known as saved, and a change that is neither saved nor
// marked is answered as one that only this engine withholds.
//
// The owner's word for the saved settings ends the mark first: nothing in them
// changes with it, and a mark that cannot be ended would hold them again after a
// restart. Then the word is refused and the hold stays.
func (s *Capability) commit(ctx context.Context, w writing) Outcome {
	if w.keep && !s.unmark() {
		s.settleMark()
		refused := s.refused(codeWriteFailed)
		// A removal that the disk has not answered may still take the mark away.
		if s.marking != nil && s.heldAlone() {
			refused.Code = heldHere[Refused]
		}
		return s.judged(refused)
	}
	outcome := s.store(ctx, w)
	var asked *settings.Reduction
	if byOwner(ctx) {
		asked, s.announced = s.announced, nil
	}
	s.settleMark()
	// His word took the mark off before the save that failed.
	if outcome.Status != Done && (s.unkept(asked) || w.keep && s.heldAlone()) {
		outcome.Code = heldHere[outcome.Status]
	}
	return s.judged(outcome)
}
