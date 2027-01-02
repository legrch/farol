//go:build darwin || linux

package document

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func TestDecodeAttemptKeepsTheLastTurnOfAnUncertainSend(t *testing.T) {
	a := attemptAt("sent", session.SentUnknown)
	a.TurnUserID = new("user")
	value := retained.Parsed(t, string(retained.Attempt(a)))
	got, err := DecodeAttempt(value, binding)
	if err != nil || got.Phase != session.SentUnknown || got.TurnUserID == nil || *got.TurnUserID != "user" || got.TurnAssistantID != nil {
		t.Fatal(got, err)
	}
	if _, err := DecodeAttempt(value, otherBinding("other")); err != attemptMismatch {
		t.Fatal(err)
	}
	a.Phase = "confirmed"
	if _, err := DecodeAttempt(retained.Parsed(t, string(retained.Attempt(a))), binding); err != Code("CONTEXT_SUMMARY_ATTEMPT_CORRUPT") {
		t.Fatal(err)
	}
}

func attemptAt(operation string, phase session.Progress) session.Attempt {
	return session.Attempt{
		OperationID:    operation,
		Binding:        binding,
		Source:         session.RetainedAgent,
		SourceBoundary: "boundary-1",
		Phase:          phase,
	}
}
