package registry

import "testing"

func TestAdmitAnswersTheNewTaskOrAClosedRefusal(t *testing.T) {
	h := opened(t)
	h.refused("task.registry.admit", `{"origin":"owner"}`, "invalid_ingress_request")
	first := h.change("task.registry.admit", `{}`)
	if first.Revision != "1" || first.Task.Lifecycle != "idle" || first.Task.Label != "ChatGPT task 1" {
		t.Fatalf("%+v", first.Task)
	}
	for range 4 {
		h.change("task.registry.admit", `{}`)
	}
	h.refused("task.registry.admit", `{}`, "TASK_CAPACITY_REACHED")
}
