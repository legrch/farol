package continuity

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Without its kept original nothing is known of a summary, and an original that
// cannot be read decides nothing.
func TestASummaryIsKnownByItsKeptOriginal(t *testing.T) {
	_, up, c := recorded("", false)
	store := newMemory()
	c.deps.Store = store
	ask := session.SummaryAsk{
		Binding: binding,
		Request: request,
	}
	key := binding.TaskID + "/" + request.OperationID
	original := session.Original{
		OperationID:    request.OperationID,
		Binding:        binding,
		Source:         request.Source,
		SourceBoundary: "other",
	}
	for range 2 {
		if _, known, err := c.known(bg, ask); known || err != nil || !up.raised[request.OperationID] {
			t.Error(known, err, up.raised)
		}
		store.originals[key] = original
	}
	store.fail = "source"
	if _, known, err := c.known(bg, ask); known || !errors.Is(err, errSummaryUnread) || !up.raised[request.OperationID] {
		t.Error(known, err, up.raised)
	}
	store.fail, original.SourceBoundary = "", request.SourceBoundary
	store.originals[key] = original
	if receipt, known, err := c.known(bg, ask); !known || err != nil || receipt.Outcome != session.ReceiptNotSubmitted || up.raised[request.OperationID] {
		t.Error(receipt, known, err, up.raised)
	}
}

type fence struct {
	clientport.ContextFences
	raised map[string]bool
	fail   bool
}

func (f *fence) Raise(_ context.Context, params clientport.RaiseParams) error {
	f.raised[params.OperationID] = true
	return nil
}

func (f *fence) Lower(_ context.Context, op string) error {
	if f.fail {
		return failed
	}
	delete(f.raised, op)
	return nil
}

func recorded(phase session.Progress, summary bool) (*traces, *fence, *Capability) {
	kept := &traces{
		attempts:  map[string]session.Attempt{},
		summaries: map[string]session.Summary{},
	}
	up := &fence{raised: map[string]bool{request.OperationID: true}}
	if phase != "" {
		kept.attempts[request.OperationID] = session.Attempt{
			OperationID: request.OperationID,
			Binding:     binding,
			Phase:       phase,
		}
	}
	if summary {
		kept.summaries[request.OperationID] = session.Summary{
			OperationID:         request.OperationID,
			Binding:             binding,
			ProviderOperationID: "provider-1",
			SourceCursor:        "cursor-1",
			Content: session.Content{
				Goal:         "goal",
				NextSafeStep: "continue",
			},
		}
	}
	c := launch(Deps{
		Traces: kept,
		Fences: up,
	})
	c.follow = true // as after a recovery
	return kept, up, c
}

func TestWhatTheRecordsKnowOfASummary(t *testing.T) {
	ask := session.SummaryAsk{
		Binding: binding,
		Request: request,
	}
	original := session.Original{
		OperationID:    request.OperationID,
		Binding:        binding,
		Source:         request.Source,
		SourceBoundary: request.SourceBoundary,
	}
	for name, c := range map[string]struct {
		attempt  session.Progress
		summary  bool
		fail     string
		outcome  session.Outcome // empty: nothing is known
		err      error
		attempts int
		raised   bool
	}{
		"none left":                 {outcome: session.ReceiptNotSubmitted},
		"one only prepared":         {attempt: session.Prepared, outcome: session.ReceiptNotSubmitted},
		"one that may have left":    {attempt: session.PossibleSend, attempts: 1, raised: true},
		"one of an unknown outcome": {attempt: session.SentUnknown, attempts: 1, raised: true},
		"a kept one":                {summary: true, outcome: session.ReceiptCompleted},
		"a kept one with its send":  {attempt: session.PossibleSend, summary: true, outcome: session.ReceiptCompleted},
		"a kept one, its send not gone": {
			attempt:  session.PossibleSend,
			summary:  true,
			fail:     "deleteAttempt",
			outcome:  session.ReceiptCompleted,
			attempts: 1,
			raised:   true,
		},
		"a summary that cannot be read": {summary: true, fail: "summary", err: errSummaryUnread, raised: true},
		"an attempt that cannot be read": {
			attempt:  session.Prepared,
			fail:     "attempt",
			err:      errSummaryUnread,
			attempts: 1,
			raised:   true,
		},
		"a prepared one that stays": {
			attempt:  session.Prepared,
			fail:     "deleteAttempt",
			err:      errSummaryUnread,
			attempts: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			kept, up, turns := recorded(c.attempt, c.summary)
			kept.fail = c.fail
			receipt, known, err := turns.traced(bg, ask, original)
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
	if _, known, err := turns.traced(bg, ask, other); known || err != nil || len(kept.summaries) != 1 || len(up.raised) != 1 {
		t.Fatal(known, err)
	}
}

// The fence goes last, and only once nothing of the turn is left.
func TestConclude(t *testing.T) {
	ask := session.SummaryAsk{
		Binding: binding,
		Request: request,
	}
	for _, fail := range []string{"deleteSummary", "deleteAttempt", ""} {
		kept, up, turns := recorded(session.PossibleSend, true)
		kept.fail = fail
		if err := turns.concludeSummary(bg, ask); (err != nil) != (fail != "") || up.raised[request.OperationID] != (fail != "") {
			t.Error(fail, err, up.raised)
		}
	}
	kept, up, turns := recorded(session.PossibleSend, true)
	up.fail = true
	if err := turns.concludeSummary(bg, ask); err != nil || len(kept.attempts)+len(kept.summaries) != 0 || len(up.raised) != 1 {
		t.Error("a fence that cannot be lowered stays up", err, up.raised)
	}
}
