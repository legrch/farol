package check

import (
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func (h host) finished(body string) (answer wire.ChatOperationRecord) {
	h.t.Helper()
	h.ok("chat.check.finish", body, "ChatOperationRecord", &answer)
	return answer
}

func TestAResultIsRetainedAsGiven(t *testing.T) {
	directory := private(t)
	h, _ := started(t, directory)
	h.begun()
	h.granted()
	held := h.finished(ended)
	result := held.Result
	if held.OperationId != one || held.Kind != "readonly" || held.Phase != "result_retained" || result == nil ||
		result.State != "completed" || result.Code != nil || result.DeltaCount != "2" ||
		result.ObservedCharacters != "9007199254740991" || result.AttachmentCount != "0" || result.StagingCleanup != nil {
		t.Fatal(held, result)
	}
	h.refused("chat.check.finish", ended, "refused", failed)
	if _, waiting := started(t, directory); len(waiting) != 1 || waiting[0].Result.State != "completed" {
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
