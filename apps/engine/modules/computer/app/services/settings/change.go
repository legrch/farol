package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ChangeCommand is one change of the document. Exactly one of Rule and Edit is
// set, or it is refused. Every value was measured and every time read by the
// caller. The checks it asks for are all kept: the durable source of a
// settlement, then the proof of a finish, then the admission.
type ChangeCommand struct {
	// Revision, when set, is the revision the change was decided over.
	Revision *uint64
	// Generation binds a guide step to the computer approval it was decided over.
	Generation *uint64
	// Rule is a change a domain rule decides over the current document. Its
	// refusal is answered as its own code.
	Rule settings.Change
	// Edit is a change the write makes; one it cannot make is invalid input.
	Edit settings.Change
	// Require is what the document must still hold for the measured values.
	Require func(*document.Object) bool
	// Saved, when set, refuses a change over the document as the file has it: what
	// is only withdrawn in memory is still there. Its refusal is answered as its
	// own code. A profile without settings has the saved default, so where nobody
	// can say what the file has, it could not be read, and the change is refused.
	Saved func(*document.Object) error
	// SkipUnchanged writes nothing for a rule that changes nothing. Otherwise
	// the document is written as it is, so that the invalidations still run.
	SkipUnchanged bool
	// Supersedes: the saved document gets a new revision also where the change
	// changes nothing, so that nothing decided before it can be saved after it.
	Supersedes bool
	// Admit is the caller's admission, asked once the rule has answered and
	// again immediately before the replacement.
	Admit func() bool
	// Holds is what a ruled document must hold to be this change's answer.
	Holds func(next, before *document.Object) bool
	// Proven says the rule proved what became of a pending app check.
	Proven bool
	// Settle is a credential settlement: written only over the durable document
	// it was decided over.
	Settle bool
	// Host is a trusted check of the Codex host.
	Host bool
	// Finishing moves setup to finished, which the first time needs Proof.
	Finishing bool
	Proof     func(*document.Object) bool
	// Beside takes what the change states and the document does not save, once
	// the turn is this change's, so that its publication can carry it. undo takes
	// it back under the same turn where the change is not done, which is shown as
	// a state of its own; it is nil where the change stated nothing.
	Beside func() (undo func())
	// Keep is the owner's word that the saved settings are what he wants: it ends
	// every hold, once it is saved. No other change does.
	Keep bool
}

// ChangeResult is its answer.
type ChangeResult struct{ Outcome }

// Change admits one change and writes it.
func (s *Service) Change(ctx context.Context, command ChangeCommand) (*ChangeResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	lost := s.lost()
	var undo func()
	if command.Beside != nil {
		undo = command.Beside()
	}
	outcome := s.change(ctx, command, undo != nil)
	if outcome.Status == Done || undo == nil {
		return &ChangeResult{s.ended(ctx, lost, command.change(), outcome)}, nil
	}
	undo()
	s.mu.lock()
	undone := s.sequence
	s.mu.unlock()
	return &ChangeResult{s.takenBack(undone, s.ended(ctx, lost, command.change(), outcome))}, nil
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

// change is what the command makes of a document.
func (c ChangeCommand) change() settings.Change {
	if c.Rule != nil {
		return c.Rule
	}
	return c.Edit
}

func matchesGeneration(current *document.Object, expected *uint64) bool {
	return expected == nil || current != nil && current.Count("computer.generation") == *expected
}

// measured is a command that stated what was measured beside the document.
func (s *Service) change(ctx context.Context, command ChangeCommand, measured bool) Outcome {
	if (command.Rule == nil) == (command.Edit == nil) {
		return s.refused(codeInvalid)
	}
	if !s.readable() {
		return s.unheard(ctx, command.change())
	}
	current := s.current()
	if command.Settle && current == nil {
		return s.refused(codeUncertain)
	}
	if command.Revision != nil && (current == nil || current.Count("revision") != *command.Revision) {
		return s.refused(codeAuthority)
	}
	if !matchesGeneration(current, command.Generation) {
		return s.refused(codeAuthority)
	}
	if command.Require != nil && (current == nil || !command.Require(current)) {
		return s.refused(codeInvalid)
	}
	if command.Saved != nil {
		saved := s.inFile()
		if saved == nil {
			return s.refused(codeReadFailed)
		}
		if err := command.Saved(saved); err != nil {
			return s.refused(code(err))
		}
	}
	w := writing{change: command.Edit, proven: command.Proven, fresh: command.Host, adopt: command.Settle,
		keep: command.Keep && byOwner(ctx), measured: measured}
	changed := false
	var written, replaced checks
	if command.Settle {
		w.proven = true
		written = append(written, s.durable(current, &changed))
	}
	if command.Finishing && (current == nil || settings.Completing(current, true)) {
		complete := func() bool {
			held := s.current()
			return held != nil && command.Proof != nil && command.Proof(held)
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
	if command.Admit != nil {
		open := func() error {
			if !command.Admit() {
				return errQuit
			}
			return nil
		}
		written, replaced = append(written, open), append(replaced, open)
	}
	w.fence = repo.DocumentFence{BeforeWrite: written.all, BeforePublication: replaced.all}
	if command.Rule != nil {
		if current == nil {
			return s.refused(codeUnavailable)
		}
		before := s.floored(current)
		next, err := command.Rule(before)
		if err != nil {
			return s.refused(code(err))
		}
		if command.Holds != nil && !command.Holds(next, before) {
			return s.refused(codeUnavailable)
		}
		if command.Admit != nil && !command.Admit() {
			return s.refused(codeAuthority)
		}
		if command.SkipUnchanged && !command.Supersedes && next == before && !s.confirms(ctx) && !(w.keep && len(s.asked) > 0) {
			return s.done()
		}
		w.change = func(*document.Object) (*document.Object, error) { return next, nil }
	}
	if command.Supersedes {
		w.change = superseding(w.change)
	}
	if !command.Host {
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
