package registry

import "testing"

func TestEditRoundTrips(t *testing.T) {
	h := opened(t)
	h.change("task.registry.admit", `{"origin":"thread","threadId":"t","epoch":"1"}`)
	for _, body := range []string{`{"taskId":"t"}`, `{"taskId":"t","label":"a","pinned":true}`, `{"taskId":"t","label":""}`} {
		h.refused("task.registry.edit", h.of(body), "invalid_ingress_request")
	}
	if got := h.change("task.registry.edit", h.of(`{"taskId":"t","label":" Name "}`)); got.Task.Label != "Name" {
		t.Fatalf("%+v", got.Task)
	}
	if got := h.change("task.registry.edit", h.of(`{"taskId":"t","pinned":true}`)); !got.Task.Pinned {
		t.Fatalf("%+v", got.Task)
	}
	h.refused("task.registry.edit", h.of(`{"taskId":"t","label":"   "}`), "TASK_COMMAND_INVALID")
}
