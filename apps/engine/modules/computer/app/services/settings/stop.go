package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// StopCommand publishes the stopped document of the original durable stop.
type StopCommand struct {
	Selection settings.Selection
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
func (s *Service) Stop(ctx context.Context, command StopCommand) (*StopResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	refused := func() *StopResult { return &StopResult{Outcome: s.refused(codeWriteFailed)} }
	lost := func() *StopResult { return &StopResult{Outcome: s.unknown(codeWriteFailed)} }
	if !s.readable() {
		return refused(), nil
	}
	original := s.current()
	if original == nil || s.lost() || settings.Uncertain(original) || command.Admit == nil ||
		command.Current == nil || command.Rule == nil || !command.Current() || !command.Selection.Selects(original) {
		return refused(), nil
	}
	next, err := command.Rule(original)
	if err != nil {
		return refused(), nil
	}
	candidate, ok := command.Selection.Stopped(original, next)
	if !ok {
		return refused(), nil
	}
	plan := command.Selection.Plan(original, candidate)
	if !command.Current() || s.current() != original {
		return refused(), nil
	}
	if err := command.Admit(ctx, plan); err != nil {
		return lost(), nil
	}
	holds := func() error {
		if !command.Current() {
			return errFenced
		}
		return s.unmoved(original)
	}
	written := s.deps.Documents.SaveConditional(original, candidate, repo.DocumentFence{BeforeWrite: holds, BeforePublication: holds})
	switch {
	case written.Publication == settings.DocumentNotWritten:
		return refused(), nil
	case written.Publication != settings.DocumentCommitted || !command.Current() || s.current() != original ||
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

// SettleCommand publishes the stop of a connector whose saved runtime is of
// unknown outcome. Whoever asks states that the tunnel client of that start has
// ended: nothing here can see it.
type SettleCommand struct{}

// SettleResult is its answer.
type SettleResult struct{ Outcome }

// Settle writes that stop. A saved runtime that is not unknown is done with
// nothing written.
func (s *Service) Settle(ctx context.Context, _ SettleCommand) (*SettleResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	if !s.readable() {
		return &SettleResult{s.refused(codeReadFailed)}, nil
	}
	return &SettleResult{s.settle(ctx)}, nil
}

// settle is Settle for a caller that holds the turn. The rule is fixed here, so
// no other change is written under its proof.
func (s *Service) settle(ctx context.Context) Outcome {
	current := s.current()
	if current == nil {
		return s.refused(codeUnavailable)
	}
	if !settings.Unsettled(current) {
		return s.done()
	}
	return s.commit(ctx, writing{change: settings.Recorded(connector.Settle), settling: true})
}
