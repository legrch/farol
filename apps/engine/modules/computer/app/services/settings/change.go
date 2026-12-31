package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ChangeCommand is one change of the settings.
type ChangeCommand request.Change

// ChangeResult is its answer.
type ChangeResult struct{ Outcome }

// Change admits one change and writes it.
func (s *Service) Change(ctx context.Context, command ChangeCommand) (*ChangeResult, error) {
	return s.change(ctx, request.Change(command), stated{})
}

// stated is what only the check of a Codex asks of its change beside it.
type stated struct {
	// saved, when set, refuses a change over the document as the file has it: what
	// is only withdrawn in memory is still there. Its refusal is answered as its
	// own code. A profile without settings has the saved default, so where nobody
	// can say what the file has, it could not be read, and the change is refused.
	saved func(*document.Object) error
	// beside takes what the change states and the document does not save, once
	// the turn is this change's, so that its publication can carry it. undo takes
	// it back under the same turn where the change is not done, which is shown as
	// a state of its own; it is nil where the change stated nothing.
	beside func() (undo func())
}

// change is Change with what is stated beside it.
func (s *Service) change(ctx context.Context, change request.Change, also stated) (*ChangeResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	lost := s.lost()
	var undo func()
	if also.beside != nil {
		undo = also.beside()
	}
	outcome := s.write(ctx, change, also.saved, undo != nil)
	if outcome.Status == Done || undo == nil {
		return &ChangeResult{s.ended(ctx, lost, change.Decided(), outcome)}, nil
	}
	undo()
	s.mu.lock()
	undone := s.sequence
	s.mu.unlock()
	return &ChangeResult{s.takenBack(undone, s.ended(ctx, lost, change.Decided(), outcome))}, nil
}

// takenBack shows the state without what a change stated beside the document: a
// reader that the change itself woke may have seen it still. undone is the state
// it was taken back over. A later one was shown without it, so none is added.
func (s *Service) takenBack(undone uint64, outcome Outcome) Outcome {
	s.mu.lock()
	defer s.mu.unlock()
	if s.sequence == undone {
		s.mark()
	}
	outcome.Sequence, outcome.Withheld, outcome.Served, outcome.Stays = s.sequence, s.withheld, s.served, s.stays
	return outcome
}

// write runs under the turn. Measured controls are already in place. The order
// is durable source, finish proof, then admission.
func (s *Service) write(ctx context.Context, change request.Change, fromFile func(*document.Object) error, measured bool) Outcome {
	if !change.Formed() {
		return s.refused(codeInvalid)
	}
	if !s.readable() {
		return s.unheard(ctx, change.Decided())
	}
	current := s.current()
	if change.Settle && current == nil {
		return s.refused(codeUncertain)
	}
	if !change.Current(current) {
		return s.refused(codeAuthority)
	}
	if !change.Required(current) {
		return s.refused(codeInvalid)
	}
	if fromFile != nil {
		saved := s.inFile()
		if saved == nil {
			return s.refused(codeReadFailed)
		}
		if err := fromFile(saved); err != nil {
			return s.refused(settings.RuleCode(err))
		}
	}
	w := writing{change: change.Edit, proven: change.Proven, fresh: change.Host, adopt: change.Settle,
		keep: change.Keep && byOwner(ctx), measured: measured}
	changed := false
	var written, replaced checks
	if change.Settle {
		w.proven = true
		written = append(written, s.durable(current, &changed))
	}
	if change.Finishing && (current == nil || settings.Completing(current, true)) {
		complete := func() bool {
			held := s.current()
			return held != nil && change.Proof != nil && change.Proof(held)
		}
		if !complete() {
			return s.refused(codeIncomplete)
		}
		replaced = append(replaced, func() error {
			if !complete() {
				return errIncomplete
			}
			return nil
		})
	}
	w.fence = repo.DocumentFence{BeforeWrite: written.all, BeforePublication: replaced.all}
	if change.Rule != nil {
		if current == nil {
			return s.refused(codeUnavailable)
		}
		before := s.floored(current)
		next, err := change.Ruled(before)
		if err != nil {
			return s.refused(settings.RuleCode(err))
		}
		if change.SkipUnchanged && !change.Supersedes && next == before && !s.confirms(ctx) && !(w.keep && !s.asked.None()) {
			return s.done()
		}
		w.change = func(*document.Object) (*document.Object, error) { return next, nil }
	}
	w.change = change.Superseded(w.change)
	if !change.Host {
		outcome := s.commit(ctx, w)
		outcome.SourceChanged = changed
		return outcome
	}
	// The withdrawal of a previous source is held through every recovery read,
	// and released only by a saved and read back host check.
	edit := w.change
	w.change = func(before *document.Object) (*document.Object, error) {
		next, err := edit(before)
		if err == nil {
			if floor, moved := settings.TaskSourceMoved(before, next); moved {
				s.mu.lock()
				s.floor = max(s.floor, floor)
				s.mark()
				s.mu.unlock()
			}
		}
		return next, err
	}
	outcome := s.commit(ctx, w)
	s.mu.lock()
	if outcome.Status == Done {
		s.floor = 0
	}
	if s.held != nil {
		s.held = settings.Floored(s.held, s.floor)
	}
	s.mark()
	shown := s.shown()
	s.mu.unlock()
	outcome.Document, outcome.Error = shown.Document, shown.Error
	// Without the floor a hold shows that it hid.
	return s.judged(outcome)
}
