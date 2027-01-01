package registry

import (
	"slices"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestStepsNamesTheCloseOfATaskAndRefusesInTheDesktopsWords(t *testing.T) {
	h := opened(t)
	h.admit()
	before := h.read()

	var steps wire.TaskRegistrySteps
	h.ok("task.registry.steps", h.named(`{"command":"close","task":"t","writable":true}`), "TaskRegistrySteps", &steps)
	if !slices.Equal(steps.Steps, []string{"remove", "context", "route"}) {
		t.Fatal(steps.Steps)
	}
	h.ok("task.registry.steps", h.named(`{"command":"cancel","task":"t","writable":true,"route":true}`), "TaskRegistrySteps", &steps)
	if !slices.Equal(steps.Steps, []string{"page"}) {
		t.Fatal(steps.Steps)
	}
	h.ok("task.registry.steps", h.named(`{"command":"activate","task":"t"}`), "TaskRegistrySteps", &steps)
	if len(steps.Steps) != 0 {
		t.Fatal(steps.Steps)
	}
	for body, code := range map[string]string{
		`{"command":"create","closed":true}`:                "TASK_OPERATION_IN_PROGRESS",
		`{"command":"create","demo":true}`:                  "TASKS_UNAVAILABLE",
		`{"command":"create","pending":true}`:               "TASK_OPERATION_IN_PROGRESS",
		`{"command":"create"}`:                              "TASK_STATE_UNAVAILABLE",
		`{"command":"create","writable":true}`:              "CHATGPT_CONNECTION_NOT_VERIFIED",
		`{"command":"create","writable":true,"ready":true}`: "TASK_ROUTE_UNAVAILABLE",
		`{"command":"pin","task":"gone","writable":true}`:   "TASK_NOT_FOUND",
	} {
		h.refused("task.registry.steps", body, code)
	}
	// Over the task that is held, the fact alone refuses.
	for body, code := range map[string]string{
		`{"command":"close","task":"t","writable":true,"busy":true}`: "TASK_OPERATION_IN_PROGRESS",
		`{"command":"cancel","task":"t","writable":true}`:            "TASK_NOT_FOUND",
	} {
		h.refused("task.registry.steps", h.named(body), code)
	}
	if after := h.read(); after.Revision != before.Revision || len(after.Tasks) != 1 {
		t.Fatalf("%+v", after)
	}
}
