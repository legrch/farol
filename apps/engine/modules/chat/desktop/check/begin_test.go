package check

import (
	"strings"
	"testing"
)

func TestACheckIsBegunOnceAndItsRecordIsItsOwn(t *testing.T) {
	directory := private(t)
	h, _ := started(t, directory)
	if got := h.begun(); !strings.Contains(got.Prompt, "the selected Farol app") {
		t.Fatal(got)
	}
	h.refused("chat.check.begin", begins, "refused", failed)
	h.refused("chat.check.begin", strings.ReplaceAll(begins, one, other), "refused", failed)
	h.refused("chat.check.begin", strings.ReplaceAll(begins, "connection", "attachment"), "refused", "invalid_ingress_request")

	// A check that a stop left before its intent sent nothing.
	again, waiting := started(t, directory)
	if len(waiting) != 0 {
		t.Fatal(waiting)
	}
	again.refused("chat.check.begin", begins, "refused", "CHATGPT_TASK_JOURNAL_ACTIVE")
	again.refused("chat.check.intent", key, "refused", failed)
}
