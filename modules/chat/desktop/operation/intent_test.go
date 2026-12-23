package operation

import "testing"

// Only the call that stored the intent is granted the Send: a second window, a
// repeat and a restarted core are answered done and not granted.
func TestAnIntentIsGrantedOnce(t *testing.T) {
	directory := private(t)
	h := started(t, directory)
	h.record("chat.operation.prepare", attempted)
	if first := h.intent(attemptKey); !first.Granted || first.Record.Phase != "dispatch_intent" {
		t.Fatal(first)
	}
	if h.intent(attemptKey).Granted {
		t.Fatal("a repeated intent permits a second Send")
	}
	again := serve(t, directory)
	again.refused("chat.operation.intent", attemptKey, "CHATGPT_TASK_JOURNAL_FAILED")
	h.refused("chat.operation.intent", `{"attempt":"`+other+`","operationId":"`+other+`"}`, "CHATGPT_TASK_JOURNAL_NOT_FOUND")
}
