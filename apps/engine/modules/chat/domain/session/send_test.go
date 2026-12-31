package session

import "testing"

func TestOnlyACompletedTurnGivesItsCodes(t *testing.T) {
	for _, code := range []string{ContentInvalid.Error(), ContentOversized.Error(), QuestionsOverflow.Error(),
		"SUMMARY_CHECKPOINT_REFUSED", "SUMMARY_SOURCE_CURSOR_MISSING", "CONTEXT_SUMMARY_CLEANUP_FAILED"} {
		if !TurnOver(code) {
			t.Error(code)
		}
	}
	for _, code := range []string{"", "CONTEXT_SUMMARY_STORE_FAILED", "SUMMARY_OUTCOME_UNKNOWN"} {
		if TurnOver(code) {
			t.Error(code)
		}
	}
}

func TestSendEnd(t *testing.T) {
	stored := func(phase Phase, code string, dispatch Dispatch) Session {
		s := New(Binding{})
		s.Phase, s.BlockedCode = phase, &code
		s.Operation = &Operation{Request: Request{OperationID: "sent"}, SummaryDispatch: dispatch}
		return s
	}
	for name, c := range map[string]struct {
		stored Session
		want   SendEnd
	}{
		"no operation":          {New(Binding{}), SendOpen},
		"blocked by its turn":   {stored(Blocked, ContentInvalid.Error(), Observed), SendToConclude},
		"blocked after it came": {stored(Blocked, ContentInvalid.Error(), ResultReceived), SendToConclude},
		"blocked otherwise":     {stored(Blocked, "CONTEXT_SUMMARY_STORE_FAILED", Observed), SendOpen},
		"an unknown outcome":    {stored(OutcomeUnknown, ContentInvalid.Error(), Observed), SendOpen},
		"its result received":   {stored(Validated, "", ResultReceived), SendReceived},
		"still awaited":         {stored(CheckpointRequested, "", Observed), SendOpen},
	} {
		if got := c.stored.SendEnd("sent"); got != c.want {
			t.Error(name, got)
		}
	}
	if got := stored(Validated, "", ResultReceived).SendEnd("other"); got != SendOpen {
		t.Error("another operation", got)
	}
}
