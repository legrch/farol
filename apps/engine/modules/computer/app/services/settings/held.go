package settings

import (
	"context"
	"errors"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// What the owner takes away and is not known as saved is withheld by this
// service while it lives, and by the mark beside the settings from there on. The
// mark is raised before anything else of such a change and removed once the
// saved settings no longer grant what it names, or the owner keeps them as they
// are. It feeds the same list that the engine holds in memory.

// reduction is a change that was to take something away and is not known as
// saved.
type reduction struct {
	// Reduction has no Lowered where nobody knows what was taken, and no Before
	// where the loss is not what the owner chose, such as a check that a rename
	// ends: then the whole of Lowered is compared.
	settings.Reduction
	// owner says that the owner made it, and not a record of Farol: the mark
	// holds it past this engine.
	owner bool
}

// over is what the reduction leaves of saved, nil where that cannot be said.
func over(taken settings.Reduction, saved *document.Object) *document.Object {
	if taken.Before == nil {
		return taken.Lowered
	}
	left, err := taken.Over(saved)
	if err != nil {
		return nil
	}
	return left
}

// from reports that the reduction still takes something away from saved.
func (r reduction) from(saved *document.Object) bool {
	left := over(r.Reduction, saved)
	return left == nil || takesAway(saved, left)
}

// alike reports two reductions that take the same away, from what either was
// asked over.
func alike(a, b settings.Reduction) bool {
	if a.Lowered == nil || b.Lowered == nil {
		return a.Lowered == b.Lowered
	}
	if (a.Before == nil) != (b.Before == nil) {
		return false
	}
	return !slices.ContainsFunc([]*document.Object{a.Before, b.Before}, func(base *document.Object) bool {
		one, other := over(a, base), over(b, base)
		return one == nil || other == nil || takesAway(one, other) || takesAway(other, one)
	})
}

// takesByHim reports that the owner's change of before takes something away by
// what he chose. A check that no longer stands for the changed document is none
// of that: it is lost with a rename too.
func takesByHim(before, candidate *document.Object) bool {
	if !takesAway(before, candidate) {
		return false
	}
	left := over(settings.Reduction{Before: before, Lowered: candidate}, before)
	return left == nil || takesAway(before, left)
}

// reduce adds what candidate takes away from before, which the caller knows to
// be something. The caller holds the turn, as for all below.
func (s *Service) reduce(ctx context.Context, before, candidate *document.Object) {
	taken := settings.Reduction{Lowered: candidate}
	if takesByHim(before, candidate) {
		taken.Before = before
	}
	s.ask(taken, byOwner(ctx) && taken.Before != nil)
}

// ask adds a reduction, once.
func (s *Service) ask(taken settings.Reduction, owner bool) {
	for i, asked := range s.asked {
		if alike(asked.Reduction, taken) {
			s.asked[i].owner = asked.owner || owner
			return
		}
	}
	s.asked = append(s.asked, reduction{taken, owner})
}

// named reports that the mark is to hold this reduction of the owner.
func (s *Service) named(taken settings.Reduction) bool {
	return slices.ContainsFunc(s.asked, func(asked reduction) bool { return asked.owner && alike(asked.Reduction, taken) })
}

// drop ends every reduction that saved shows as made: it no longer grants what
// was to be taken away. One that is not known never ends so.
func (s *Service) drop(saved *document.Object) {
	s.asked = slices.DeleteFunc(slices.Clone(s.asked), func(asked reduction) bool { return !asked.from(saved) })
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
	if s.announced != nil && !slices.ContainsFunc(held.Reductions, func(one settings.Reduction) bool { return alike(one, *s.announced) }) {
		held.Reductions = append(held.Reductions, *s.announced)
	}
	return held
}

// record brings the mark to that, and writes nothing where it holds it already.
// A failure is tried again: by the next change, and beside the window's asking.
func (s *Service) record(asked []reduction) {
	held := s.kept(asked)
	if !s.recalled || s.recorded && sameHeld(s.onDisk, held) {
		return
	}
	var err error
	switch {
	case s.deps.Held == nil:
		err = errNoMark
	case held.None():
		// One that stays where it is says that nothing is held.
		if err = s.deps.Held.Remove(); err != nil {
			err = s.deps.Held.Write(held)
		}
	default:
		err = s.deps.Held.Write(held)
	}
	s.onDisk, s.recorded = held, err == nil
	s.mu.lock()
	defer s.mu.unlock()
	s.unmarked = err != nil && s.deps.Held != nil
	if s.unmarked {
		s.remark = s.deps.Now().Add(roomRetry)
	}
}

// unmark ends the mark for the owner's word that the saved settings stand, and
// reports that the next start finds nothing held. What was asked stays held here
// until that word is saved.
func (s *Service) unmark() bool {
	s.announced = nil
	s.record(nil)
	return s.recorded || s.deps.Held == nil
}

func sameHeld(a, b settings.HeldAccess) bool {
	within := func(all, some []settings.Reduction) bool {
		return !slices.ContainsFunc(some, func(one settings.Reduction) bool {
			return !slices.ContainsFunc(all, func(other settings.Reduction) bool { return alike(other, one) })
		})
	}
	return a.Unknown == b.Unknown && within(a.Reductions, b.Reductions) && within(b.Reductions, a.Reductions)
}

// recall reads the mark before the document is. Until a document is read that
// shows otherwise, all of it is held.
func (s *Service) recall() {
	if s.recalled {
		return
	}
	s.recalled, s.recorded = true, true
	if s.deps.Held == nil {
		return
	}
	s.onDisk = s.deps.Held.Read()
	if s.onDisk.None() {
		return
	}
	for _, taken := range s.onDisk.Reductions {
		s.ask(taken, true)
	}
	if s.onDisk.Unknown {
		s.ask(settings.Reduction{}, true)
	}
	s.holdBack()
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
	if saved := s.inFile(); saved != nil {
		s.drop(saved)
	}
	s.record(s.asked)
	s.judge()
}

// unkept reports a reduction of the owner that this engine alone withholds: the
// mark could not be written, so the next start of Farol serves the file.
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

// AnnounceCommand is a change of the owner that is about to be made.
type AnnounceCommand struct{ Change settings.Change }

// AnnounceResult is its answer.
type AnnounceResult struct{}

// Announce raises the mark for a change that takes something away, before
// anything is stopped for it: whatever ends Farol from there on leaves the mark
// or the saved change. The change itself, or Retract, follows it.
func (s *Service) Announce(ctx context.Context, command AnnounceCommand) (*AnnounceResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	switch {
	case !byOwner(ctx) || command.Change == nil:
	case s.lost():
		s.miss(ctx, command.Change)
		s.record(s.asked)
		s.judge()
	default:
		// Over a file that cannot be read, the last document known is compared.
		s.readable()
		if s.announced = s.lowers(command.Change); s.announced != nil {
			s.record(s.asked)
		}
	}
	return &AnnounceResult{}, nil
}

// lowers is what the owner's change is to take away from the last document
// known, nil where that is nothing of what he chose.
func (s *Service) lowers(change settings.Change) *settings.Reduction {
	current := s.current()
	if current == nil {
		return nil
	}
	before := s.floored(current)
	s.mu.lock()
	floor := s.floor
	s.mu.unlock()
	// Whether the connector stops is not known yet, and is no part of what the
	// change takes away.
	candidate, err := settings.Publication(before, change, settings.Write{Floor: floor, Unstopped: true})
	if err != nil || !takesByHim(before, candidate) {
		return nil
	}
	return &settings.Reduction{Before: before, Lowered: candidate}
}

// unheard refuses a change over a file that a write left unread. What the owner
// was to take away with it is held.
func (s *Service) unheard(ctx context.Context, change settings.Change) Outcome {
	code := codeReadFailed
	if byOwner(ctx) && change != nil {
		if taken := s.lowers(change); taken != nil {
			s.announced = nil
			s.retain(ctx, *taken)
			if s.unkept(taken) {
				code = heldHere[Refused]
			}
		}
	}
	return s.refused(code)
}

// RetractCommand says that the announced change was not made. Unknown says that
// nobody knows what became of what was asked before it, such as a Stop.
type RetractCommand struct{ Unknown bool }

// RetractResult is its answer.
type RetractResult struct {
	// Code is what the answer to the command has to say instead of its own code:
	// what the owner took away is held by this engine alone, so that a restart of
	// Farol may give it back. It is empty where the mark holds it, or nothing does.
	Code string
}

// Retract takes the announced change off the mark, or holds it where the answer
// to it is unknown. What was not saved before it stays.
func (s *Service) Retract(ctx context.Context, command RetractCommand) (*RetractResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	announced := s.announced
	if !command.Unknown || announced == nil {
		s.finish()
		// A lost writer took it as missed when it was announced. As there, the
		// loss may have withdrawn nothing yet.
		if command.Unknown && byOwner(ctx) && s.lost() {
			_ = s.fence(ctx)
			if s.heldAlone() {
				return &RetractResult{Code: heldHere[Unknown]}, nil
			}
		}
		return &RetractResult{}, nil
	}
	s.announced = nil
	s.retain(ctx, *announced)
	if s.unkept(announced) {
		return &RetractResult{Code: heldHere[Unknown]}, nil
	}
	return &RetractResult{}, nil
}

// retain holds a change of the owner that did not reach the writer, and
// withdraws what is published, which grants what he took away. The approval is
// owed, so that the next reading of the file judges it.
func (s *Service) retain(ctx context.Context, taken settings.Reduction) {
	s.ask(taken, true)
	s.settleMark()
	s.inherited = true
	s.mu.lock()
	s.owed, s.heldBack = true, false
	s.mu.unlock()
	if current := s.current(); s.lost() {
		// The state says what came of it.
		_ = s.fence(ctx)
	} else if current != nil && !s.covered(s.floored(current)) {
		s.serve(ctx)
	}
	s.judge()
}

// miss keeps a change of the owner that a lost writer refused, for the next
// start: compared with the file, which may still be read.
func (s *Service) miss(ctx context.Context, change settings.Change) {
	saved, err := s.deps.Documents.Load()
	if err != nil || saved == nil {
		s.ask(settings.Reduction{}, true)
		s.holdBack()
		return
	}
	s.inherit(ctx, saved, change)
}
