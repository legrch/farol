package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// PublishCommand is what the desktop's call for a publication carries.
type PublishCommand struct {
	// Withheld says that the engine before this one withheld a change which nobody
	// can name, and Unanswered are the owner's changes it gave no answer to.
	Withheld   bool
	Unanswered []Asked
	Operations []request.Operation
	Barrier    *request.Barrier
}

// PublishResult is its answer.
type PublishResult struct {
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
func (s *Service) Publish(ctx context.Context, command PublishCommand) (*PublishResult, error) {
	defer s.startProbe(ctx)
	left := command.left()
	if left.Unknown || len(left.Changes) > 0 {
		if _, err := s.Withhold(ctx, left); err != nil {
			return nil, err
		}
	}
	// Only a publication withdraws what a connector that runs is bound to.
	if s.deps.Publication != nil {
		release, code := s.deps.Publication(ctx)
		if release == nil {
			return &PublishResult{Outcome: s.refused(code)}, nil
		}
		defer release()
	}
	s.turn.lock()
	defer s.turn.unlock()
	if !s.readable() {
		return &PublishResult{Outcome: s.refused(codeReadFailed)}, nil
	}
	result := &PublishResult{Outcome: s.judged(s.serve(ctx))}
	if result.Status == Done {
		for _, op := range command.Operations {
			result.Settled = append(result.Settled, op.ID)
		}
		result.Overflow = command.Withheld || command.Barrier != nil
	}
	return result, nil
}

// left is what the engine before this one left open. A change that cannot be read
// counts as one that nobody can name.
func (c PublishCommand) left() WithholdCommand {
	barrier := c.Barrier
	if barrier == nil && c.Withheld {
		// An unreadable log has no provable end.
		barrier = &request.Barrier{}
	}
	remaining, unknown := request.Outstanding(c.Operations, barrier)
	left := WithholdCommand{Unknown: unknown}
	for _, open := range c.Unanswered {
		remaining = append(remaining, request.Asked(open))
	}
	for _, open := range remaining {
		change, err := open.Decided()
		if err != nil || !admission.Applied(open.Kind) {
			left.Unknown = true
			continue
		}
		if open.Kind == "commands" {
			change = settings.RecoverCommands(change)
		}
		left.Changes = append(left.Changes, change)
	}
	return left
}

// serve is Publish over a readable document, for a caller that holds the turn.
func (s *Service) serve(ctx context.Context) Outcome {
	current := s.current()
	if current == nil || s.lost() || s.doubted != nil || s.authority == nil {
		return s.refused(codeUnavailable)
	}
	if !s.covered(s.floored(current)) {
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
	s.mu.lock()
	s.mark()
	s.mu.unlock()
	return s.done()
}

// unpublish withdraws what is published over a document that is held back, and
// may be there from before it was. A Stop that restricts refuses the call after
// the engine has ended the publication for itself; the next publication or change
// after that Stop asks it again, a restore does not. The caller holds the turn and
// has found no withdrawal in doubt.
func (s *Service) unpublish(ctx context.Context) error {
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
func (s *Service) commit(ctx context.Context, w writing) Outcome {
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
