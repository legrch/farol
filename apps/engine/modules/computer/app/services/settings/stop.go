package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// StopCommand publishes the stopped document of the original durable stop.
type StopCommand struct {
	Selection settings.Selection
}

// StopWriter binds the rule and journal reservation for one stop.
type StopWriter struct {
	Settings *Service
	// Rule is the stopped publication over the current document.
	Rule settings.Change
	// Admit records the intent in the journal before any save.
	Admit func(context.Context, journal.StopSettingsPlan) error
	// Current says the reservation of the stop still holds.
	Current func() bool
}

// StopResult carries the receipt of a committed save.
type StopResult struct {
	Outcome
	Receipt journal.StopSettingsReceipt
}

// Stop is one shot: a lost intent answer or a readback that does not match is
// unknown, never recovered by matching bytes or by another save.
func (w StopWriter) Stop(ctx context.Context, command StopCommand) (*StopResult, error) {
	s := w.Settings
	s.turn.lock()
	defer s.turn.unlock()
	refused := func() *StopResult { return &StopResult{Outcome: s.refused(codeWriteFailed)} }
	lost := func() *StopResult { return &StopResult{Outcome: s.unknown(codeWriteFailed)} }
	if !s.readable() {
		return refused(), nil
	}
	original := s.current()
	if original == nil || s.lost() || settings.Uncertain(original) || w.Admit == nil ||
		w.Current == nil || w.Rule == nil || !w.Current() || !command.Selection.Selects(original) {
		return refused(), nil
	}
	next, err := w.Rule(original)
	if err != nil {
		return refused(), nil
	}
	candidate, ok := command.Selection.Stopped(original, next)
	if !ok {
		return refused(), nil
	}
	plan := command.Selection.Plan(original, candidate)
	if !w.Current() || s.current() != original {
		return refused(), nil
	}
	if err := w.Admit(ctx, plan); err != nil {
		return lost(), nil
	}
	holds := func() error {
		if !w.Current() {
			return errFenced
		}
		return s.unmoved(original)
	}
	written := s.deps.Documents.SaveConditional(original, candidate, repo.DocumentFence{BeforeWrite: holds, BeforePublication: holds})
	switch {
	case written.Publication == settings.DocumentNotWritten:
		return refused(), nil
	case written.Publication != settings.DocumentCommitted || !w.Current() || s.current() != original ||
		!command.Selection.Matches(written.Document, candidate, plan):
		s.lose()
		return lost(), nil
	}
	if !s.adopt(written.Document) {
		return lost(), nil
	}
	return &StopResult{Outcome: s.done(), Receipt: settings.Receipt(plan)}, nil
}

// noFence is a write with nothing of the caller's to ask.
var noFence repo.DocumentFence
