package settings

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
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
	// lowered is the document it asked for; nil where it is not known.
	lowered *document.Object
	// owner says that the owner made it, and not a record of Farol: the mark
	// holds it past this engine.
	owner bool
}

// from reports that the reduction still takes something away from saved.
func (r reduction) from(saved *document.Object) bool {
	return r.lowered == nil || takesAway(saved, r.lowered)
}

// alike reports two documents that take the same away.
func alike(a, b *document.Object) bool {
	if a == b || a == nil || b == nil {
		return a == b
	}
	return !takesAway(a, b) && !takesAway(b, a)
}

// his is what the owner's change of before takes away and nothing beside it: a
// check that no longer stands for the changed document is none of his. It is nil
// where he takes nothing.
func his(before, candidate *document.Object) *document.Object {
	lowered, err := document.Parse(settings.Lowered(before, candidate, before))
	if err != nil {
		lowered = candidate
	}
	if !takesAway(before, lowered) {
		return nil
	}
	return lowered
}

// reduce adds what candidate takes away from before, which the caller knows to
// be something. The caller holds the turn, as for all below.
func (s *Service) reduce(ctx context.Context, before, candidate *document.Object) {
	if byOwner(ctx) {
		if lowered := his(before, candidate); lowered != nil {
			s.ask(lowered, true)
			return
		}
	}
	s.ask(candidate, false)
}

// ask adds a reduction, once.
func (s *Service) ask(lowered *document.Object, owner bool) {
	for i, asked := range s.asked {
		if alike(asked.lowered, lowered) {
			s.asked[i].owner = asked.owner || owner
			return
		}
	}
	s.asked = append(s.asked, reduction{lowered, owner})
}

// named reports that the mark is to hold this document of the owner.
func (s *Service) named(lowered *document.Object) bool {
	return slices.ContainsFunc(s.asked, func(asked reduction) bool {
		return asked.owner && asked.lowered != nil && alike(asked.lowered, lowered)
	})
}

// drop ends every reduction that saved shows as made: it no longer grants what
// was to be taken away. One that is not known never ends so.
func (s *Service) drop(saved *document.Object) {
	s.asked = slices.DeleteFunc(slices.Clone(s.asked), func(asked reduction) bool { return !asked.from(saved) })
}

// over are the reductions over next, which a change makes of before: what they
// take away stays taken, and what the change gives beside it is given. Those of
// a record of Farol stay as they are unless all is set.
func (s *Service) over(before, next *document.Object, all bool) []reduction {
	out := slices.Clone(s.asked)
	for i, asked := range out {
		if asked.lowered == nil || !asked.owner && !all {
			continue
		}
		if lowered, err := document.Parse(settings.Lowered(before, asked.lowered, next)); err == nil {
			out[i].lowered = lowered
		}
	}
	return out
}

// kept is what the mark is to hold now: the owner's reductions among asked, and
// the one that is announced.
func (s *Service) kept(asked []reduction) repo.HeldAccess {
	var held repo.HeldAccess
	for _, one := range asked {
		switch {
		case !one.owner:
		case one.lowered == nil:
			held.Unknown = true
		default:
			held.Lowered = append(held.Lowered, one.lowered)
		}
	}
	if s.announced != nil && !slices.ContainsFunc(held.Lowered, func(d *document.Object) bool { return alike(d, s.announced) }) {
		held.Lowered = append(held.Lowered, s.announced)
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
		err = s.deps.Held.Remove()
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

func sameHeld(a, b repo.HeldAccess) bool {
	within := func(all, some []*document.Object) bool {
		return !slices.ContainsFunc(some, func(one *document.Object) bool {
			return !slices.ContainsFunc(all, func(d *document.Object) bool { return alike(d, one) })
		})
	}
	return a.Unknown == b.Unknown && within(a.Lowered, b.Lowered) && within(b.Lowered, a.Lowered)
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
	for _, lowered := range s.onDisk.Lowered {
		s.ask(lowered, true)
	}
	if s.onDisk.Unknown {
		s.ask(nil, true)
	}
	s.hold()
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

// hold withholds the approval over what an engine before this one, or a writer
// that is lost, left: what is published may still be there.
func (s *Service) hold() {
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

// settleMark drops what the document as it now stands shows as saved, and has
// the mark say what is left.
func (s *Service) settleMark() {
	// What is only withdrawn by the floor of a host check is not saved so.
	if current := s.current(); current != nil && !s.lost() && !s.unread {
		s.drop(current)
	}
	s.record(s.asked)
	s.judge()
}

// unkept reports a reduction of the owner that this engine alone withholds: the
// mark could not be written, so the next start of Farol serves the file.
func (s *Service) unkept(lowered *document.Object) bool {
	return lowered != nil && !s.recorded && s.named(lowered)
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
	case s.readable() && s.current() != nil:
		before := s.floored(s.current())
		if asked := decided(command.Change, before); asked != nil {
			s.announced = his(before, asked)
			s.record(s.asked)
		}
	}
	return &AnnounceResult{}, nil
}

// decided is what the change makes of the document, nil where it makes none.
func decided(change settings.Change, before *document.Object) *document.Object {
	asked, err := change(before)
	if err != nil {
		return nil
	}
	lowered, err := document.Parse(asked)
	if err != nil {
		return nil
	}
	return lowered
}

// RetractCommand says that the announced change was refused before it was made.
type RetractCommand struct{}

// RetractResult is its answer.
type RetractResult struct{}

// Retract takes the announced change off the mark. What was not saved before it
// stays.
func (s *Service) Retract(context.Context, RetractCommand) (*RetractResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	s.finish()
	return &RetractResult{}, nil
}

// miss keeps a change of the owner that a lost writer refused, for the next
// start: compared with the file, which may still be read.
func (s *Service) miss(ctx context.Context, change settings.Change) {
	saved, err := s.deps.Documents.Load()
	if err != nil || saved == nil {
		s.ask(nil, true)
		s.hold()
		return
	}
	s.inherit(ctx, s.floored(saved), change)
}
