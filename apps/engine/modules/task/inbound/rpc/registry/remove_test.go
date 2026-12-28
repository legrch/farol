package registry

import (
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestDeleteSaysWhetherTheContextIsGone(t *testing.T) {
	kept := &contexts{}
	h := keeping(t, kept)
	h.ok("task.registry.open", `{}`, "TaskRegistryState", &wire.TaskRegistryState{})
	task := h.admit()
	h.refused("task.context.delete", `{"taskId":"`+task+`"}`, "TASK_OPERATION_IN_PROGRESS")
	for _, want := range []string{"deleted", "failed"} {
		var got wire.TaskContextDeletion
		h.ok("task.context.delete", `{"taskId":"gone"}`, "TaskContextDeletion", &got)
		if got.Status != want {
			t.Fatal(got.Status, want)
		}
		kept.err = errors.New("disk")
	}
	h.exact("task.context.delete", `{"taskId":"gone"}`, `{"status":"failed"}`)
	kept.err = nil
	h.exact("task.context.delete", `{"taskId":"gone"}`, `{"status":"deleted"}`)
	for _, body := range []string{`{}`, `{"taskId":""}`, `{"taskId":"gone","unknown":1}`} {
		h.refused("task.context.delete", body, "invalid_ingress_request")
	}
	if out := h.call("task.context.delete", "", `{"taskId":"gone"}`); out.Code != "invalid_ingress_request" {
		t.Fatal(out.Code)
	}
}
