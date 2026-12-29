package settings

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// reduction is a change that was to take something away and is not known as
// saved.
type reduction struct {
	settings.Reduction
	// owner says that the owner made it, and not a record of Farol: the mark
	// holds it past this engine.
	owner bool
}

// reduce adds what candidate takes away from before, which the caller knows to
// be something. The caller holds the turn, as for all below.
func (s *Service) reduce(ctx context.Context, before, candidate *document.Object) {
	taken := settings.Reduction{Lowered: candidate}
	if settings.TakenByChoice(before, candidate) {
		taken.Before = before
	}
	s.ask(taken, byOwner(ctx) && taken.Before != nil)
}

// ask adds a reduction, once.
func (s *Service) ask(taken settings.Reduction, owner bool) {
	for i, asked := range s.asked {
		if asked.Same(taken) {
			s.asked[i].owner = asked.owner || owner
			return
		}
	}
	s.asked = append(s.asked, reduction{taken, owner})
}

// named reports that the mark is to hold this reduction of the owner.
func (s *Service) named(taken settings.Reduction) bool {
	return slices.ContainsFunc(s.asked, func(asked reduction) bool { return asked.owner && asked.Same(taken) })
}

// drop ends every reduction that saved shows as made: it no longer grants what
// was to be taken away. One that is not known never ends so.
func (s *Service) drop(saved *document.Object) {
	s.asked = slices.DeleteFunc(slices.Clone(s.asked), func(asked reduction) bool { return !asked.Takes(saved) })
}

// rebased are the reductions over next, which the owner's change makes of before.
// One that names what was taken stays as it is. Of any other, what it takes away
// from before stays taken, and what the change gives beside it is given.
func (s *Service) rebased(before, next *document.Object) []reduction {
	out := slices.Clone(s.asked)
	for i, asked := range out {
		if asked.Lowered == nil || asked.Before != nil {
			continue
		}
		if lowered, err := (settings.Reduction{Before: before, Lowered: asked.Lowered}).Over(next); err == nil {
			out[i].Lowered = lowered
		}
	}
	return out
}

// kept is what the mark is to hold now: the owner's reductions among asked, and
// the one that is announced.
func (s *Service) kept(asked []reduction) settings.HeldAccess {
	var held settings.HeldAccess
	for _, one := range asked {
		switch {
		case !one.owner:
		case one.Lowered == nil:
			held.Unknown = true
		default:
			held.Reductions = append(held.Reductions, one.Reduction)
		}
	}
	if s.announced != nil && !slices.ContainsFunc(held.Reductions, func(one settings.Reduction) bool { return one.Same(*s.announced) }) {
		held.Reductions = append(held.Reductions, *s.announced)
	}
	return held
}

func sameHeld(a, b settings.HeldAccess) bool {
	within := func(all, some []settings.Reduction) bool {
		return !slices.ContainsFunc(some, func(one settings.Reduction) bool {
			return !slices.ContainsFunc(all, func(other settings.Reduction) bool { return other.Same(one) })
		})
	}
	return a.Unknown == b.Unknown && within(a.Reductions, b.Reductions) && within(b.Reductions, a.Reductions)
}

// compare ends what the document that was read shows as saved, for a start.
func (s *Service) compare() {
	if len(s.asked) == 0 {
		return
	}
	s.settleMark()
	if len(s.asked) == 0 {
		s.inherited = false
		s.mu.lock()
		s.owed, s.heldBack = false, false
		s.mu.unlock()
	}
	s.judge()
}

// holdBack keeps the approval back over what an engine before this one, or a writer
// that is lost, left: what is published may still be there.
func (s *Service) holdBack() {
	s.inherited = true
	s.mu.lock()
	s.owed, s.heldBack = true, true
	s.mu.unlock()
}

// ended is the answer to one change of the owner, also to one that was refused
// before it was written. lost says that the writer was lost before it.
func (s *Service) ended(ctx context.Context, lost bool, change settings.Change, outcome Outcome) Outcome {
	switch {
	case lost:
		return s.missed(ctx, change, outcome)
	case byOwner(ctx):
		s.finish()
		return s.judged(outcome)
	}
	return outcome
}

// finish is the end of one change of the owner: what is not known as saved stays
// in the mark, and nothing else does.
func (s *Service) finish() {
	s.announced = nil
	s.settleMark()
}

// settleMark drops what the file shows as saved, and has the mark say what is
// left. What is only withdrawn under the floor of a host check is still in the
// file, and the next start serves it.
func (s *Service) settleMark() {
	s.collect()
	if saved := s.inFile(); saved != nil {
		s.drop(saved)
	}
	s.record()
	s.judge()
}

// unkept reports a reduction of the owner that this engine alone withholds: the
// mark could not be written, or not in time, so the next start of Farol serves
// the file.
func (s *Service) unkept(taken *settings.Reduction) bool {
	return taken != nil && !s.recorded && s.named(*taken) && !s.mayServe()
}

// heldAlone reports the same of anything that the owner took away.
func (s *Service) heldAlone() bool {
	return !s.recorded && !s.kept(s.asked).None() && !s.mayServe()
}

// mayServe reports that the withdrawal failed and the engine's own hold did too,
// so that nobody can say that the access is withheld.
func (s *Service) mayServe() bool {
	return errors.Is(s.doubted, errServed) || s.cut != nil && errors.Is(s.cut.err, errServed)
}
