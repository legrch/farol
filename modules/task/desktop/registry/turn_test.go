package registry

import "testing"

func TestATurnRoundTrips(t *testing.T) {
	h := opened(t)
	admitted := h.change("task.registry.admit", `{"origin":"owner"}`)
	id := admitted.Task.TaskId
	turn := h.of(`{"taskId":"` + id + `","epoch":"3"}`)
	if begun := h.change("task.registry.begin", turn); begun.Revision != "2" || begun.Task.Lifecycle != "running" || begun.Task.TurnInFlight {
		t.Fatalf("%+v", begun.Task)
	}
	if launched := h.change("task.registry.launch", turn); launched.Revision != "3" || !launched.Task.TurnInFlight {
		t.Fatalf("%+v", launched.Task)
	}
	old := h.of(`{"taskId":"` + id + `","epoch":"2"`)
	h.refused("task.registry.begin", old+`}`, "TASK_TURN_STALE")
	h.refused("task.registry.launch", old+`}`, "TASK_TURN_STALE")
	h.refused("task.registry.settle", old+`,"result":"completed"}`, "TASK_TURN_STALE")
	h.refused("task.registry.begin", h.of(`{"taskId":"other","epoch":"3"}`), "TASK_NOT_FOUND")
	h.refused("task.registry.begin", h.of(`{"taskId":"`+id+`","epoch":"0"}`), "TASK_COMMAND_INVALID")
	// A command that names another admission of the task writes nothing.
	h.refused("task.registry.settle", `{"taskId":"`+id+`","turnId":"another","epoch":"3","result":"completed"}`, "TASK_TURN_STALE")
	settled := h.change("task.registry.settle", h.of(`{"taskId":"`+id+`","epoch":"3","result":"outcome_unknown"}`))
	// Leaving flight and the new lifecycle are a step each.
	if settled.Revision != "5" || settled.Task.Lifecycle != "outcome_unknown" || settled.Task.TurnInFlight {
		t.Fatalf("%+v", settled.Task)
	}
}
