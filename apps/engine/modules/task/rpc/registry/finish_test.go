package registry

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAnUncertainCancelIsKeptAsUnknown(t *testing.T) {
	h := opened(t)
	h.admit()
	h.change("task.registry.observe", h.of(`{"taskId":"t","activity":"running"}`))
	h.refused("task.registry.cancelled", `{"ticket":"ticket","result":"cancelled"}`, "TASK_TURN_STALE")
	var ticket wire.TaskRegistryTicket
	h.ok("task.registry.cancel", h.of(`{"taskId":"t"}`), "TaskRegistryTicket", &ticket)
	got := h.change("task.registry.cancelled", `{"ticket":"`+ticket.Ticket+`","result":"outcome_unknown"}`)
	if got.Task.Lifecycle != "outcome_unknown" {
		t.Fatalf("%+v", got.Task)
	}
}
