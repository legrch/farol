package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestOnlyACompletedTurnGivesItsCodes(t *testing.T) {
	for _, code := range []string{domain.ErrCheckpointContentInvalid.Error(), domain.ErrCheckpointContentOversized.Error(), domain.ErrCheckpointQuestionsOverflow.Error(),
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
		s.phase, s.blockedCode = phase, &code
		s.operation = &Operation{
			Request:         Request{OperationID: "sent"},
			SummaryDispatch: dispatch,
		}
		return s
	}
	for name, c := range map[string]struct {
		stored Session
		want   SendEnd
	}{
		"no operation":          {New(Binding{}), SendOpen},
		"blocked by its turn":   {stored(Blocked, domain.ErrCheckpointContentInvalid.Error(), Observed), SendToConclude},
		"blocked after it came": {stored(Blocked, domain.ErrCheckpointContentInvalid.Error(), ResultReceived), SendToConclude},
		"blocked otherwise":     {stored(Blocked, "CONTEXT_SUMMARY_STORE_FAILED", Observed), SendOpen},
		"an unknown outcome":    {stored(OutcomeUnknown, domain.ErrCheckpointContentInvalid.Error(), Observed), SendOpen},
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
