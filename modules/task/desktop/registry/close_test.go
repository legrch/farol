package registry

import "testing"

func TestCloseAnswersTheRevisionWithoutTheTask(t *testing.T) {
	h := opened(t)
	h.change("task.registry.admit", `{"origin":"thread","threadId":"t","epoch":"1"}`)
	if got := h.change("task.registry.close", h.of(`{"taskId":"t"}`)); got.Revision != "2" || got.Task != nil {
		t.Fatalf("%+v", got)
	}
	h.refused("task.registry.close", h.of(`{"taskId":"t"}`), "TASK_NOT_FOUND")
}
