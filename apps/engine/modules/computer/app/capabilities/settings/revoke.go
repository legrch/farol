package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// reduce adds what candidate takes away from before, which the caller knows to
// be something. The caller holds the turn, as for all below.
func (s *Capability) reduce(ctx context.Context, before, candidate *document.Object) {
	taken := reduction.Taken(before, candidate)
	s.asked = s.asked.With(taken, byOwner(ctx) && taken.Before != nil)
}

// compare ends what the document that was read shows as saved, for a start.
func (s *Capability) compare() {
	if s.asked.None() {
		return
	}
	s.settleMark()
	if s.asked.None() {
		s.inherited = false
		s.mu.Lock()
		s.owed, s.heldBack = false, false
		s.mu.Unlock()
	}
	s.judge()
}

// holdBack keeps the approval back over what an engine before this one, or a writer
// that is lost, left: what is published may still be there.
func (s *Capability) holdBack() {
	s.inherited = true
	s.mu.Lock()
	s.owed, s.heldBack = true, true
	s.mu.Unlock()
}

// ended is the answer to one change of the owner, also to one that was refused
// before it was written. lost says that the writer was lost before it.
func (s *Capability) ended(ctx context.Context, lost bool, change settings.Change, outcome Outcome) Outcome {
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
func (s *Capability) finish() {
	s.announced = nil
	s.settleMark()
}

// settleMark drops what the file shows as saved, and has the mark say what is
// left. What is only withdrawn under the floor of a host check is still in the
// file, and the next start serves it.
func (s *Capability) settleMark() {
	s.collect()
	if saved := s.inFile(); saved != nil {
		s.asked = s.asked.After(saved)
	}
	s.record()
	s.judge()
}

// unkept reports a reduction of the owner that this engine alone withholds: the
// mark could not be written, or not in time, so the next start of Farol serves
// the file.
func (s *Capability) unkept(taken *reduction.Reduction) bool {
	return taken != nil && !s.disk.recorded && s.asked.Owned(*taken) && !s.mayServe()
}

// heldAlone reports the same of anything that the owner took away.
func (s *Capability) heldAlone() bool {
	return !s.disk.recorded && !s.asked.Marked(s.announced).None() && !s.mayServe()
}

// mayServe reports that the withdrawal failed and the engine's own hold did too,
// so that nobody can say that the access is withheld.
func (s *Capability) mayServe() bool {
	return errors.Is(s.doubted, errServed) || s.cut != nil && errors.Is(s.cut.err, errServed)
}
