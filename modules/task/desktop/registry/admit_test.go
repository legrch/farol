package registry

import "testing"

func TestAdmitAnswersTheNewTaskOrAClosedRefusal(t *testing.T) {
	h := opened(t)
	for _, body := range []string{`{"origin":"thread"}`, `{"origin":"owner","threadId":"t"}`, `{"origin":"other"}`, `{"origin":"thread","threadId":""}`} {
		h.refused("task.registry.admit", body, "invalid_ingress_request")
	}
	owner := h.change("task.registry.admit", `{"origin":"owner"}`)
	thread := h.change("task.registry.admit", `{"origin":"thread","threadId":"t"}`)
	if owner.Revision != "1" || owner.Task.Lifecycle != "idle" || thread.Revision != "2" || thread.Task.TaskId != "t" || thread.Task.SessionId != "t" {
		t.Fatalf("%+v %+v", owner.Task, thread.Task)
	}
	h.refused("task.registry.admit", `{"origin":"thread","threadId":"t"}`, "TASK_ROUTE_UNAVAILABLE")
	// 120 code points are a thread's identity, 121 are not.
	long := `{"origin":"thread","threadId":"` + repeat("é", 121) + `"}`
	h.refused("task.registry.admit", long, "TASK_IDENTITY_INVALID")
	for range 3 {
		h.change("task.registry.admit", `{"origin":"owner"}`)
	}
	h.refused("task.registry.admit", `{"origin":"owner"}`, "TASK_CAPACITY_REACHED")
}
