package registry

import (
	"slices"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestStepsNamesTheCloseOfATaskAndRefusesInTheDesktopsWords(t *testing.T) {
	h := opened(t)
	h.change("task.registry.admit", valid["task.registry.admit"])
	before := h.read()

	var steps wire.TaskRegistrySteps
	h.ok("task.registry.steps", `{"command":"close","task":"t","writable":true}`, "TaskRegistrySteps", &steps)
	if !slices.Equal(steps.Steps, []string{"remove", "input", "context", "route"}) {
		t.Fatal(steps.Steps)
	}
	h.ok("task.registry.steps", `{"command":"cancel","task":"t","writable":true,"route":true,"turn":"running"}`, "TaskRegistrySteps", &steps)
	if !slices.Equal(steps.Steps, []string{"turn"}) {
		t.Fatal(steps.Steps)
	}
	h.ok("task.registry.steps", `{"command":"activate","task":"t"}`, "TaskRegistrySteps", &steps)
	if len(steps.Steps) != 0 {
		t.Fatal(steps.Steps)
	}
	for body, code := range map[string]string{
		`{"command":"create","closed":true}`:                                              "TASK_OPERATION_IN_PROGRESS",
		`{"command":"create","demo":true}`:                                                "TASKS_UNAVAILABLE",
		`{"command":"create","pending":true}`:                                             "TASK_OPERATION_IN_PROGRESS",
		`{"command":"create"}`:                                                            "TASK_STATE_UNAVAILABLE",
		`{"command":"create","writable":true}`:                                            "CHATGPT_CONNECTION_NOT_VERIFIED",
		`{"command":"create","writable":true,"ready":true}`:                               "TASK_ROUTE_UNAVAILABLE",
		`{"command":"pin","task":"gone","writable":true}`:                                 "TASK_NOT_FOUND",
		`{"command":"cancel","task":"t","writable":true,"route":true,"turn":"admitting"}`: "TASK_CANCEL_NOT_YET_BOUND",
		`{"command":"thread","task":"t","closing":true}`:                                  "TASK_CLOSING",
		`{"command":"thread","task":"n","writable":true,"pending":true}`:                  "TASK_ROUTE_BUSY",
		`{"command":"thread","task":"","writable":true,"ready":true}`:                     "TASK_IDENTITY_INVALID",
	} {
		h.refused("task.registry.steps", body, code)
	}
	if after := h.read(); after.Revision != before.Revision || len(after.Tasks) != 1 {
		t.Fatalf("%+v", after)
	}
}
