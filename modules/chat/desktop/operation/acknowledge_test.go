package operation

import "testing"

func TestAcknowledgeEndsARetainedResultOnly(t *testing.T) {
	h := started(t, private(t))
	h.preview(shared, one)
	h.refused("chat.operation.acknowledge", key, "CHATGPT_TASK_JOURNAL_TRANSITION")
	h.sent(shared, one)
	h.retained()
	if held := h.record("chat.operation.acknowledge", key); held.Phase != "delivery_acknowledged" || held.Result == nil {
		t.Fatal(held)
	}
}
