package operation

import "testing"

// Only the call that stored the intent is granted the Send: a second window, a
// repeat and a restarted core are answered done and not granted.
func TestAnIntentIsGrantedOnce(t *testing.T) {
	directory := private(t)
	h := started(t, directory)
	h.record("chat.operation.prepare", previews)
	if first := h.intent(key); !first.Granted || first.Record.Phase != "dispatch_intent" {
		t.Fatal(first)
	}
	if h.intent(key).Granted {
		t.Fatal("a repeated intent permits a second Send")
	}
	again := serve(t, directory)
	again.refused("chat.operation.intent", key, "CHATGPT_TASK_JOURNAL_FAILED")
	h.refused("chat.operation.intent", `{"operationId":"`+other+`"}`, "CHATGPT_TASK_JOURNAL_NOT_FOUND")
}
