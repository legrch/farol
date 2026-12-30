package continuity

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// traces is what a summary turn recorded; fail names one call that fails.
type traces struct {
	attempts  map[string]session.Attempt
	summaries map[string]session.Summary
	fail      string
}

func (t *traces) err(call string) error {
	if t.fail == call {
		return failed
	}
	return nil
}

func (t *traces) Attempt(_ context.Context, _ session.Binding, op string) (session.Attempt, bool, error) {
	a, ok := t.attempts[op]
	return a, ok, t.err("attempt")
}

func (t *traces) DeleteAttempt(_ context.Context, _ session.Binding, op string) error {
	if err := t.err("deleteAttempt"); err != nil {
		return err
	}
	delete(t.attempts, op)
	return nil
}

func (t *traces) Summary(_ context.Context, _ session.Binding, op string) (session.Summary, bool, error) {
	s, ok := t.summaries[op]
	return s, ok, t.err("summary")
}

func (t *traces) DeleteSummary(_ context.Context, _ session.Binding, op string) error {
	if err := t.err("deleteSummary"); err != nil {
		return err
	}
	delete(t.summaries, op)
	return nil
}

type fence struct {
	raised map[string]bool
	fail   bool
}

func (f *fence) Raise(_ context.Context, op, _ string) error {
	f.raised[op] = true
	return nil
}

func (f *fence) Lower(_ context.Context, op string) error {
	if f.fail {
		return failed
	}
	delete(f.raised, op)
	return nil
}

func recorded(phase session.Progress, summary bool) (*traces, *fence, *SummaryTurns) {
	kept := &traces{attempts: map[string]session.Attempt{}, summaries: map[string]session.Summary{}}
	up := &fence{raised: map[string]bool{request.OperationID: true}}
	if phase != "" {
		kept.attempts[request.OperationID] = session.Attempt{OperationID: request.OperationID, Binding: binding, Phase: phase}
	}
	if summary {
		kept.summaries[request.OperationID] = session.Summary{OperationID: request.OperationID, Binding: binding,
			ProviderOperationID: "provider-1", SourceCursor: "cursor-1",
			Content: session.Content{Goal: "goal", NextSafeStep: "continue"}}
	}
	return kept, up, NewSummaryTurns(SummaryDependencies{Traces: kept, Fence: up})
}

func TestWhatTheRecordsKnowOfASummary(t *testing.T) {
	ask := session.SummaryAsk{Binding: binding, Request: request}
	original := session.Original{OperationID: request.OperationID, Binding: binding, Source: request.Source, SourceBoundary: request.SourceBoundary}
	for name, c := range map[string]struct {
		attempt  session.Progress
		summary  bool
		fail     string
		outcome  session.Outcome // empty: nothing is known
		err      error
		attempts int
		raised   bool
	}{
		"none left":                      {outcome: session.ReceiptNotSubmitted},
		"one only prepared":              {attempt: session.Prepared, outcome: session.ReceiptNotSubmitted},
		"one that may have left":         {attempt: session.PossibleSend, attempts: 1, raised: true},
		"one of an unknown outcome":      {attempt: session.SentUnknown, attempts: 1, raised: true},
		"a kept one":                     {summary: true, outcome: session.ReceiptCompleted},
		"a kept one with its send":       {attempt: session.PossibleSend, summary: true, outcome: session.ReceiptCompleted},
		"a kept one, its send not gone":  {attempt: session.PossibleSend, summary: true, fail: "deleteAttempt", outcome: session.ReceiptCompleted, attempts: 1, raised: true},
		"a summary that cannot be read":  {summary: true, fail: "summary", err: client.ErrSummaryUnread, raised: true},
		"an attempt that cannot be read": {attempt: session.Prepared, fail: "attempt", err: client.ErrSummaryUnread, attempts: 1, raised: true},
		"a prepared one that stays":      {attempt: session.Prepared, fail: "deleteAttempt", err: client.ErrSummaryUnread, attempts: 1},
	} {
		t.Run(name, func(t *testing.T) {
			kept, up, turns := recorded(c.attempt, c.summary)
			kept.fail = c.fail
			receipt, known, err := turns.Known(bg, ask, original)
			if receipt.Outcome != c.outcome || known != (c.outcome != "") || !errors.Is(err, c.err) ||
				len(kept.attempts) != c.attempts || up.raised[request.OperationID] != c.raised {
				t.Fatal(receipt, known, err, kept.attempts, up.raised)
			}
		})
	}
	// An original of another request says nothing.
	kept, up, turns := recorded("", true)
	other := original
	other.SourceBoundary = "other"
	if _, known, err := turns.Known(bg, ask, other); known || err != nil || len(kept.summaries) != 1 || len(up.raised) != 1 {
		t.Fatal(known, err)
	}
}

// The fence goes last, and only once nothing of the turn is left.
func TestConclude(t *testing.T) {
	ask := session.SummaryAsk{Binding: binding, Request: request}
	for _, fail := range []string{"deleteSummary", "deleteAttempt", ""} {
		kept, up, turns := recorded(session.PossibleSend, true)
		kept.fail = fail
		if err := turns.Conclude(bg, ask); (err != nil) != (fail != "") || up.raised[request.OperationID] != (fail != "") {
			t.Error(fail, err, up.raised)
		}
	}
	kept, up, turns := recorded(session.PossibleSend, true)
	up.fail = true
	if err := turns.Conclude(bg, ask); err != nil || len(kept.attempts)+len(kept.summaries) != 0 || len(up.raised) != 1 {
		t.Error("a fence that cannot be lowered stays up", err, up.raised)
	}
}
