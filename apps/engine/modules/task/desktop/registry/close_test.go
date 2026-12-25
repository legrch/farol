package registry

import "testing"

func TestCloseAnswersTheRevisionWithoutTheTask(t *testing.T) {
	h := opened(t)
	h.admit()
	if got := h.change("task.registry.close", h.of(`{"taskId":"t"}`)); got.Revision != "2" || got.Task != nil {
		t.Fatalf("%+v", got)
	}
	h.refused("task.registry.close", `{"taskId":"gone","turnId":"turn"}`, "TASK_NOT_FOUND")
}
