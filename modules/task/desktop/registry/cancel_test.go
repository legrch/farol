package registry

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestCancelRoundTrips(t *testing.T) {
	h := opened(t)
	h.change("task.registry.admit", `{"origin":"thread","threadId":"t","epoch":"1"}`)
	h.change("task.registry.begin", h.of(`{"taskId":"t","epoch":"1"}`))
	var ticket wire.TaskRegistryTicket
	h.ok("task.registry.cancel", h.of(`{"taskId":"t","epoch":"1"}`), "TaskRegistryTicket", &ticket)
	if ticket.Revision != "1" || ticket.Ticket == "" {
		t.Fatalf("%+v", ticket)
	}
	body := `{"ticket":"` + ticket.Ticket + `","epoch":"1","result":"cancelled"}`
	cancelled := h.change("task.registry.cancelled", body)
	if cancelled.Revision != "2" || cancelled.Task.Lifecycle != "cancelled" {
		t.Fatalf("%+v", cancelled.Task)
	}
	h.refused("task.registry.cancelled", body, "TASK_TURN_STALE")
	h.refused("task.registry.cancel", h.of(`{"taskId":"t","epoch":"1"}`), "TASK_NOT_RUNNING")
}
