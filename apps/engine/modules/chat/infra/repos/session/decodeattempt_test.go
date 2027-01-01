//go:build darwin || linux

package session

import (
	"testing"

	"github.com/legrch/farol/tests/support/retained"
)

func TestDecodeAttemptKeepsTheLastTurnOfAnUncertainSend(t *testing.T) {
	a := attemptAt("sent", Unresolved)
	a.TurnUserID = new("user")
	value := parsed(t, string(retained.Attempt(a)))
	got, err := DecodeAttempt(value, binding)
	if err != nil || got.Phase != Unresolved || got.TurnUserID == nil || *got.TurnUserID != "user" || got.TurnAssistantID != nil {
		t.Fatal(got, err)
	}
	if _, err := DecodeAttempt(value, otherBinding("other")); err != attemptMismatch {
		t.Fatal(err)
	}
	a.Phase = "confirmed"
	if _, err := DecodeAttempt(parsed(t, string(retained.Attempt(a))), binding); err != Code("CONTEXT_SUMMARY_ATTEMPT_CORRUPT") {
		t.Fatal(err)
	}
}
