package registry

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestCancelRoundTrips(t *testing.T) {
	h := opened(t)
	h.admit()
	h.refused("task.registry.cancel", h.of(`{"taskId":"t"}`), "TASK_NOT_RUNNING")
	h.change("task.registry.observe", h.of(`{"taskId":"t","activity":"running"}`))
	var ticket wire.TaskRegistryTicket
	h.ok("task.registry.cancel", h.of(`{"taskId":"t"}`), "TaskRegistryTicket", &ticket)
	if ticket.Revision != "2" || ticket.Ticket == "" {
		t.Fatalf("%+v", ticket)
	}
	body := `{"ticket":"` + ticket.Ticket + `","result":"cancelled"}`
	cancelled := h.change("task.registry.cancelled", body)
	if cancelled.Revision != "3" || cancelled.Task.Lifecycle != "cancelled" {
		t.Fatalf("%+v", cancelled.Task)
	}
	h.refused("task.registry.cancelled", body, "TASK_TURN_STALE")
	h.refused("task.registry.cancel", h.of(`{"taskId":"t"}`), "TASK_NOT_RUNNING")
}
