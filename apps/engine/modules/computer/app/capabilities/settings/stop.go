package settings

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// StopParams is the selected document, the rule and the journal reservation of one
// stop.
type StopParams struct {
	Selection settings.Selection
	// Rule is the stopped publication over the current document.
	Rule settings.Change
	// Admit records the intent in the journal before any save.
	Admit func(context.Context, journal.StopSettingsPlan) error
	// Current says the reservation of the stop still holds.
	Current func() bool
}

// StopResult is the answer of a stop: it carries the receipt of a committed save.
type StopResult struct {
	Outcome
	Receipt journal.StopSettingsReceipt
}

// Stop publishes the stopped document of the original durable stop. It is one
// shot: a lost intent answer or a readback that does not match is
// unknown, never recovered by matching bytes or by another save.
func (s *Capability) Stop(ctx context.Context, params StopParams) *StopResult {
	selection := params.Selection
	defer s.enter(context.WithoutCancel(ctx))()
	refused := func() *StopResult { return &StopResult{Outcome: s.refused(codeWriteFailed)} }
	lost := func() *StopResult { return &StopResult{Outcome: s.unknown(codeWriteFailed)} }
	if !s.readable(ctx) {
		return refused()
	}
	original := s.current()
	if original == nil || s.lost() || settings.Uncertain(original) || params.Admit == nil ||
		params.Current == nil || params.Rule == nil || !params.Current() || !selection.Selects(original) {
		return refused()
	}
	next, err := params.Rule(original)
	if err != nil {
		return refused()
	}
	candidate, ok := selection.Stopped(original, next)
	if !ok {
		return refused()
	}
	plan := selection.Plan(original, candidate)
	if !params.Current() || s.current() != original {
		return refused()
	}
	s.pauseClaude(ctx, candidate)
	if err := params.Admit(ctx, plan); err != nil {
		return lost()
	}
	holds := func() error {
		if !params.Current() {
			return errFenced
		}
		return s.unmoved(original)
	}
	written := s.deps.Documents.ReplaceDocument(repoport.ReplaceDocumentParams{
		Expected: original,
		Next:     candidate,
		Fence: repoport.DocumentFence{
			BeforeWrite:       holds,
			BeforePublication: holds,
		},
	})
	switch {
	case written.Written == document.NotWritten:
		return refused()
	case written.Written != document.Committed || !params.Current() || s.current() != original ||
		!selection.Matches(written.Document, candidate, plan):
		s.lose()
		return lost()
	}
	if !s.adopt(written.Document) {
		return lost()
	}
	return &StopResult{
		Outcome: s.done(),
		Receipt: settings.Receipt(plan),
	}
}
