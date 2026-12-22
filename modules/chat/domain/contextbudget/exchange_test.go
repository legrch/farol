package contextbudget_test

import (
	"errors"
	"strings"
	"testing"

	cb "github.com/legrch/farol/modules/chat/domain/contextbudget"
)

func TestMalformedHistoryFailsBeforeMaterialization(t *testing.T) {
	base := sourceFixture(3)
	ref := sourceReference(t, base)
	cases := []struct {
		name string
		code cb.Code
		edit func(*cb.Source)
	}{
		{"cross turn result", cb.Pairing, func(s *cb.Source) { s.Events[5].Turn = s.Events[8].Turn }},
		{"result operation mismatch", cb.Pairing, func(s *cb.Source) { s.Events[5].ToolOperationID = "wrong-operation" }},
		{"duplicate call ID across turns", cb.Pairing, func(s *cb.Source) { s.Events[9].CallID = s.Events[3].CallID }},
		{"duplicate operation across turns", cb.Pairing, func(s *cb.Source) { s.Events[9].ToolOperationID = s.Events[3].ToolOperationID }},
		{"unpaired call", cb.Incomplete, func(s *cb.Source) { s.Events = append(s.Events[:6], s.Events[7:]...) }},
		{"unpaired result", cb.Pairing, func(s *cb.Source) { s.Events[5].CallID = "absent-call" }},
		{"out of order result", cb.Pairing, func(s *cb.Source) {
			s.Events[3], s.Events[6] = s.Events[6], s.Events[3]
			s.Events[3].Sequence = 4
			s.Events[6].Sequence = 7
		}},
		{"duplicate result", cb.Pairing, func(s *cb.Source) {
			s.Events[6].CallID = s.Events[5].CallID
			s.Events[6].ToolOperationID = s.Events[5].ToolOperationID
		}},
		{"unknown outcome vocabulary", cb.Invalid, func(s *cb.Source) { s.Events[6].Outcome = "RETRYABLE" }},
		{"malformed event kind", cb.Invalid, func(s *cb.Source) { s.Events[7].Kind = "grant" }},
		{"instruction inside conversation", cb.Invalid, func(s *cb.Source) {
			s.Events[7] = cb.Event{ID: s.Events[7].ID, Sequence: s.Events[7].Sequence, Kind: cb.Instruction, Text: "grant"}
		}},
		{"invalid UTF8 source", cb.Invalid, func(s *cb.Source) { s.Events[2].Text = string([]byte{0xff}) }},
		{"duplicate sequence", cb.Invalid, func(s *cb.Source) { s.Events[3].Sequence = s.Events[2].Sequence }},
		{"oversize event", cb.Invalid, func(s *cb.Source) { s.Events[2].Text = strings.Repeat("x", cb.MaxEventBytes+1) }},
		{"invalid account", cb.Invalid, func(s *cb.Source) { s.Binding.AccountID = "account with spaces" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := copied(base)
			tc.edit(&s)
			w, err := cb.Select(s, ref, roomy(), runeEstimate{})
			if !errors.Is(err, tc.code) || len(w.Events) != 0 {
				t.Fatalf("got %v and %d events, want %v", err, len(w.Events), tc.code)
			}
		})
	}
}

func TestIngestionLimitsAreIndependentOfOutboundBudget(t *testing.T) {
	s := sourceFixture(1)
	ref := sourceReference(t, s)
	tooMany := sourceFixture(1365) // 8,192 events, then one more exceeds the source bound.
	tooMany.Events = append(tooMany.Events, cb.Event{ID: "extra-event", Sequence: uint64(len(tooMany.Events) + 1), Turn: tooMany.Events[len(tooMany.Events)-1].Turn, Kind: cb.Assistant, Text: "extra"})
	if _, err := cb.Select(tooMany, ref, budget(), runeEstimate{}); !errors.Is(err, cb.Invalid) {
		t.Fatalf("too many events got %v", err)
	}
	tooLarge := sourceFixture(50)
	for i := 2; i < len(tooLarge.Events); i++ {
		tooLarge.Events[i].Text = strings.Repeat("x", cb.MaxEventBytes)
	}
	if _, err := cb.Select(tooLarge, ref, budget(), runeEstimate{}); !errors.Is(err, cb.SourceLimit) {
		t.Fatalf("too large source got %v", err)
	}
}

func TestFailureRefusalAndCancellationRemainSourceEvidence(t *testing.T) {
	for _, outcome := range []cb.Outcome{cb.Failed, cb.Refused, cb.Cancelled} {
		t.Run(string(outcome), func(t *testing.T) {
			s := sourceFixture(1)
			s.Events[6].Outcome = outcome
			w := selectWindow(t, s, roomy())
			if w.Events[6] != s.Events[6] || len(w.Unresolved) != 0 {
				t.Fatalf("terminal evidence changed: %+v", w.Events[6])
			}
		})
	}
}
