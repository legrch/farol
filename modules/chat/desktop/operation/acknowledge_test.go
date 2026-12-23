package operation

import "testing"

func TestAcknowledgeEndsARetainedResultOnly(t *testing.T) {
	h := started(t, private(t))
	h.record("chat.operation.prepare", previews)
	h.refused("chat.operation.acknowledge", key, "CHATGPT_TASK_JOURNAL_TRANSITION")
	h.intent(key)
	h.record("chat.operation.retain", finished)
	if held := h.record("chat.operation.acknowledge", key); held.Phase != "delivery_acknowledged" || held.Result == nil {
		t.Fatal(held)
	}
}
