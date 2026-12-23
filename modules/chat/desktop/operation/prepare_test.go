package operation

import "testing"

func TestPreparedAnswersTheStoredRecordAndRefusesASecondOne(t *testing.T) {
	h := started(t, private(t))
	held := h.record("chat.operation.prepare", previews)
	if held.OperationId != one || held.Phase != "prepared" || held.Kind != "readonly" || held.Result != nil || len(held.CreatedAt) != 24 {
		t.Fatal(held)
	}
	h.refused("chat.operation.prepare", `{"operationId":"`+other+`","kind":"attachment"}`, "CHATGPT_TASK_JOURNAL_ACTIVE")
}

// A journal that was not recovered in this run takes no change.
func TestNothingIsPreparedBeforeRecovery(t *testing.T) {
	serve(t, private(t)).refused("chat.operation.prepare", previews, "CHATGPT_TASK_JOURNAL_FAILED")
}
