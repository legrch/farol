package session

import "testing"

// The outcomes are spelled as the desktop app sends them.
func TestReceiptOutcomeNames(t *testing.T) {
	got := []Outcome{
		ReceiptNotSubmitted, ReceiptCompleted, ReceiptReady, ReceiptAwaiting, ReceiptNotOffered,
		ReceiptConfirmed, ReceiptRetired, ReceiptBlocked, ReceiptUnknown,
	}
	want := []Outcome{
		"not_submitted", "completed", "ready", "awaiting_confirmation", "not_offered",
		"confirmed", "retired", "blocked", "outcome_unknown",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%q want %q", got[i], want[i])
		}
	}
}
