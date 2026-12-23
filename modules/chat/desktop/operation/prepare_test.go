package operation

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestPreparedAnswersTheStoredRecordAndRefusesASecondOne(t *testing.T) {
	h := started(t, private(t))
	held := h.record("chat.operation.prepare", attempted)
	if held.OperationId != one || held.Phase != "prepared" || held.Kind != "readonly" || held.Result != nil || len(held.CreatedAt) != 24 {
		t.Fatal(held)
	}
	h.refused("chat.operation.prepare", `{"attempt":"`+one+`","operationId":"`+one+`","kind":"attachment"}`, "CHATGPT_TASK_JOURNAL_CONFLICT")
}

// A journal that was not recovered in this run takes no change.
func TestNothingIsPreparedBeforeRecovery(t *testing.T) {
	serve(t, private(t)).refused("chat.operation.prepare", attempted, "CHATGPT_TASK_JOURNAL_FAILED")
}

// The preview and the intent of the shared journal are the task owner's: no
// call of the desktop writes them, so none grants a Send past the owner.
func TestTheSharedJournalTakesNoPreviewAndNoIntentFromTheDesktop(t *testing.T) {
	h := started(t, private(t))
	h.refused("chat.operation.prepare", `{"operationId":"`+one+`","kind":"attachment"}`, "invalid_ingress_request")
	var held wire.ChatOperationFound
	h.ok("chat.operation.read", `{}`, "ChatOperationFound", &held)
	if held.Record != nil {
		t.Fatal(held)
	}
	h.preview()
	h.refused("chat.operation.intent", key, "invalid_ingress_request")
	h.ok("chat.operation.read", `{}`, "ChatOperationFound", &held)
	if held.Record.Phase != "prepared" {
		t.Fatal(held.Record)
	}
}
