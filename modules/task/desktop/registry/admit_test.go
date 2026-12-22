package registry

import "testing"

func TestAdmitAnswersTheNewTaskOrAClosedRefusal(t *testing.T) {
	h := opened(t)
	for _, body := range []string{
		`{"origin":"thread"}`, `{"origin":"thread","threadId":"t"}`, `{"origin":"thread","epoch":"1"}`,
		`{"origin":"owner","threadId":"t"}`, `{"origin":"owner","epoch":"1"}`, `{"origin":"other"}`,
		`{"origin":"thread","threadId":"","epoch":"1"}`,
		// No frame carries half of a surrogate pair, so none reaches a task.
		`{"origin":"thread","threadId":"a\ud800","epoch":"1"}`, `{"origin":"thread","threadId":"a\udc00","epoch":"1"}`,
	} {
		h.refused("task.registry.admit", body, "invalid_ingress_request")
	}
	owner := h.change("task.registry.admit", `{"origin":"owner"}`)
	thread := h.change("task.registry.admit", `{"origin":"thread","threadId":"t","epoch":"1"}`)
	if owner.Revision != "1" || owner.Task.Lifecycle != "idle" || thread.Revision != "2" || thread.Task.TaskId != "t" || thread.Task.SessionId != "t" {
		t.Fatalf("%+v %+v", owner.Task, thread.Task)
	}
	h.refused("task.registry.admit", `{"origin":"thread","threadId":"t","epoch":"1"}`, "TASK_ROUTE_UNAVAILABLE")
	// 120 code points are a thread's identity, 121 are not.
	long := `{"origin":"thread","epoch":"1","threadId":"` + repeat("é", 121) + `"}`
	h.refused("task.registry.admit", long, "TASK_IDENTITY_INVALID")
	for range 3 {
		h.change("task.registry.admit", `{"origin":"owner"}`)
	}
	h.refused("task.registry.admit", `{"origin":"owner"}`, "TASK_CAPACITY_REACHED")
}
