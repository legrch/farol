package settings

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Stopped is the answer of a stop: it carries the receipt of a committed save.
type Stopped struct {
	Outcome
	Receipt journal.StopSettingsReceipt
}

// Stop publishes the stopped document of the original durable stop. It is one
// shot: a lost intent answer or a readback that does not match is
// unknown, never recovered by matching bytes or by another save.
func (w StopWriter) Stop(ctx context.Context, selection settings.Selection) *Stopped {
	s := w.Settings
	defer s.enter(context.WithoutCancel(ctx))()
	refused := func() *Stopped { return &Stopped{Outcome: s.refused(codeWriteFailed)} }
	lost := func() *Stopped { return &Stopped{Outcome: s.unknown(codeWriteFailed)} }
	if !s.readable(ctx) {
		return refused()
	}
	original := s.current()
	if original == nil || s.lost() || settings.Uncertain(original) || w.Admit == nil ||
		w.Current == nil || w.Rule == nil || !w.Current() || !selection.Selects(original) {
		return refused()
	}
	next, err := w.Rule(original)
	if err != nil {
		return refused()
	}
	candidate, ok := selection.Stopped(original, next)
	if !ok {
		return refused()
	}
	plan := selection.Plan(original, candidate)
	if !w.Current() || s.current() != original {
		return refused()
	}
	s.pauseClaude(ctx, candidate)
	if err := w.Admit(ctx, plan); err != nil {
		return lost()
	}
	holds := func() error {
		if !w.Current() {
			return errFenced
		}
		return s.unmoved(original)
	}
	written := s.deps.Documents.SaveConditional(repoport.SaveConditionalParams{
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
	case written.Written != document.Committed || !w.Current() || s.current() != original ||
		!selection.Matches(written.Document, candidate, plan):
		s.lose()
		return lost()
	}
	if !s.adopt(written.Document) {
		return lost()
	}
	return &Stopped{
		Outcome: s.done(),
		Receipt: settings.Receipt(plan),
	}
}

// StopWriter binds the rule and journal reservation for one stop.
type StopWriter struct {
	Settings *Capability
	// Rule is the stopped publication over the current document.
	Rule settings.Change
	// Admit records the intent in the journal before any save.
	Admit func(context.Context, journal.StopSettingsPlan) error
	// Current says the reservation of the stop still holds.
	Current func() bool
}

// Stop is the owner's stop turn under the publication of an owner's stop over
// the selected revision.
func (s *Capability) Stop(ctx context.Context, stopped capabilityport.AuthorityRecordsStopParams) *capabilityport.AuthorityRecordsStopResult {
	revision := stopped.Selection.ExpectedRevision
	at := stamp(stopped.At)
	writer := StopWriter{
		Settings: s,
		Admit:    stopped.Admit,
		Current:  stopped.Current,
		Rule: settings.Recorded(func(s connector.Settings) (connector.Delta, error) {
			return connector.PublishStop(s, connector.Stop{
				Purpose:  connector.StopRequested,
				Revision: &revision,
			}, at)
		}),
	}
	result := writer.Stop(ctx, stopped.Selection)
	return &capabilityport.AuthorityRecordsStopResult{
		Recorded: result.recorded(),
		Receipt:  result.Receipt,
	}
}

// noFence is a write with nothing of the caller's to ask.
var noFence repoport.DocumentFence
