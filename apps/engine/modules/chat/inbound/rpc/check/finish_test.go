package check

import (
	"context"
	"strings"
	"testing"

	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func (h host) finished(body string) wire.ChatOperationRecord {
	h.t.Helper()
	var answer wire.ChatCheckFinished
	h.ok("chat.check.finish", body, "ChatCheckFinished", &answer)
	return answer.Record
}

func TestTimeoutCountsSurviveDelivery(t *testing.T) {
	directory := private(t)
	h, _ := started(t, directory)
	h.begun()
	h.granted()
	held := h.finished(ended)
	result := held.Result
	if held.OperationId != one || held.Kind != "readonly" || held.Phase != "result_retained" || result == nil ||
		result.State != "outcome_unknown" || result.Code == nil || *result.Code != "CHATGPT_TASK_TIMEOUT" || result.DeltaCount != "2" ||
		result.ObservedCharacters != "9007199254740991" || result.AttachmentCount != "0" || result.StagingCleanup != nil {
		t.Fatal(held, result)
	}
	h.refused("chat.check.finish", ended, "refused", failed)
	if _, waiting := started(t, directory); len(waiting) != 1 || waiting[0].Result.State != "outcome_unknown" {
		t.Fatal(waiting)
	}
}

func TestAStopBeforeTheIntentIsRetainedAsOne(t *testing.T) {
	h, _ := started(t, private(t))
	h.begun()
	if held := h.finished(unsent); held.Phase != "result_retained" || *held.Result.Code != "CHATGPT_SUBMIT_UNAVAILABLE" {
		t.Fatal(held)
	}
}

// Without an intent nothing was sent, whatever the page says, and a count that no
// record holds is not clipped.
func TestAResultThatCannotBeIsRefused(t *testing.T) {
	h, _ := started(t, private(t))
	h.begun()
	h.refused("chat.check.finish", ended, "refused", "CHATGPT_TASK_JOURNAL_TRANSITION")
	h.refused("chat.check.finish", unsent, "unknown", failed)

	h, _ = started(t, private(t))
	h.begun()
	h.granted()
	h.refused("chat.check.finish", strings.ReplaceAll(ended, "9007199254740991", "18446744073709551615"), "refused", failed)
}

func TestNoPageStateOrFreeCodeIsTaken(t *testing.T) {
	h, _ := started(t, private(t))
	h.begun()
	for _, bad := range []string{
		strings.Replace(unsent, "CHATGPT_SUBMIT_UNAVAILABLE", "answer", 1),
		strings.Replace(unsent, `"event":`, `"probe":{},"event":`, 1),
		strings.Replace(unsent, `"event":`, `"state":"completed","event":`, 1),
		strings.Replace(unsent, "CHATGPT_SUBMIT_UNAVAILABLE", "ANYTHING", 1),
	} {
		h.refused("chat.check.finish", bad, "refused", "invalid_ingress_request")
	}
	var got wire.ChatCheckFinished
	h.ok("chat.check.finish", strings.Replace(unsent, "CHATGPT_SUBMIT_UNAVAILABLE", "session", 1), "ChatCheckFinished", &got)
	if got.Cause == nil || *got.Cause != "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" || got.Record.Result == nil || *got.Record.Result.Code != "CHATGPT_SUBMIT_UNAVAILABLE" {
		t.Fatal(got)
	}
}

func TestCancellationBeforeSubmitAllowsAnotherCheck(t *testing.T) {
	h, _ := started(t, private(t))
	h.begun()
	held := h.finished(strings.Replace(unsent, "CHATGPT_SUBMIT_UNAVAILABLE", "CHATGPT_TASK_CANCELLED", 1))
	if held.Result == nil || held.Result.State != "failed_before_submit" || held.Result.Code == nil || *held.Result.Code != "CHATGPT_TASK_CANCELLED" {
		t.Fatal(held)
	}
	var next wire.ChatCheckBegun
	h.ok("chat.check.begin", strings.Replace(begins, one, other, 1), "ChatCheckBegun", &next)
}

func TestOutputOnAnUnsentCheckLeavesItsIntentForRecovery(t *testing.T) {
	for _, body := range []string{
		strings.Replace(unsent, "CHATGPT_SUBMIT_UNAVAILABLE", "throw", 1),
		strings.NewReplacer(
			"not_attempted", "awaiting_acknowledgement",
			"CHATGPT_SUBMIT_UNAVAILABLE", "throw",
			`"notDispatched":false`, `"notDispatched":true`,
		).Replace(unsent),
	} {
		directory := private(t)
		h, _ := started(t, directory)
		h.begun()
		if !h.granted() {
			t.Fatal("intent refused")
		}
		body = strings.Replace(body, `"observedCharacters":"0"`, `"observedCharacters":"1"`, 1)
		h.refused("chat.check.finish", body, "refused", "CHATGPT_TASK_JOURNAL_TRANSITION")
		got, err := h.ledger.Read(context.Background(), ledger.ReadQuery{Journal: operation.Journal{Attempt: one}})
		if err != nil || !got.Found || got.Record.Phase != operation.Intended || got.Record.HasResult {
			t.Fatal(got, err)
		}
		if _, waiting := started(t, directory); len(waiting) != 1 || waiting[0].Result.State != operation.OutcomeUnknown {
			t.Fatal(waiting)
		}
	}
}
