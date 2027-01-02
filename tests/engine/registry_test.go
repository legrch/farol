//go:build darwin || linux

package engine

import (
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// tasks reads the live tasks by their identity.
func (e *engine) tasks() map[string]wire.TaskRegistryTask {
	e.t.Helper()
	state := data[wire.TaskRegistryState](e.t, "TaskRegistryState", e.ok("task.registry.read", wire.Empty{}, ""))
	byID := map[string]wire.TaskRegistryTask{}
	for _, task := range state.Tasks {
		byID[task.TaskId] = task
	}
	return byID
}

// registers changes the task registry and answers the changed task.
func (e *engine) registers(method, operation string, body any) wire.TaskRegistryTask {
	e.t.Helper()
	changed := data[wire.TaskRegistryChange](e.t, "TaskRegistryChange", e.ok("task.registry."+method, body, operation))
	if changed.Task == nil {
		e.t.Fatalf("%s changed no task", method)
	}
	return *changed.Task
}

// signedInBuild names the build that saw the sign-in.
var signedInBuild = strings.Repeat("a", 64)

// signsIn saves that ChatGPT was seen signed in. No task starts before it.
func (e *engine) signsIn() {
	e.t.Helper()
	e.change("signed-in", "observeChatGpt", map[string]any{
		"preserve": false,
		"observation": map[string]string{
			"state":             "authenticated",
			"profile":           "chatgpt.app-partition/1",
			"runtimeGeneration": "partition:" + signedInBuild,
			"buildId":           signedInBuild,
			"protocol":          "chatgpt-page-readiness/1",
		},
	})
}

// works admits a task whose page is seen at work.
func (e *engine) works(name string) wire.TaskRegistryTask {
	e.t.Helper()
	task := e.registers("admit", "admit-"+name, wire.Empty{})
	running := "running"
	seen := e.registers("observe", "observe-"+name, wire.TaskRegistryObserve{
		TaskId:   task.TaskId,
		TurnId:   task.TurnId,
		Activity: &running,
	})
	if seen.Lifecycle != "running" {
		e.t.Fatalf("the task at work: %+v", seen)
	}
	return seen
}

// The owner's tasks: one cancelled at work, one left at work when the engine is
// killed. The next run reads both back and ends neither as completed.
func TestTheTaskRegistryIsReadBackAfterARestart(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.signsIn()
	e.ok("task.registry.open", wire.Empty{}, "open-tasks")
	cancelled, left := e.works("cancelled"), e.works("left")
	ticket := data[wire.TaskRegistryTicket](t, "TaskRegistryTicket", e.ok("task.registry.cancel",
		wire.TaskRegistryRef{
			TaskId: cancelled.TaskId,
			TurnId: cancelled.TurnId,
		}, "cancel"))
	if done := e.registers("cancelled", "cancelled", wire.TaskRegistryCancelled{
		Ticket: ticket.Ticket,
		Result: "cancelled",
	}); done.Lifecycle != "cancelled" {
		t.Fatalf("cancelled: %+v", done)
	}

	e.kill(t)
	next := fx.start(t)
	next.ok("task.registry.open", wire.Empty{}, "open-tasks-again")
	tasks := next.tasks()
	if got := tasks[cancelled.TaskId]; got.Lifecycle != "cancelled" {
		t.Fatalf("the cancelled task: %+v", got)
	}
	// Nobody saw how the other one ended.
	if got := tasks[left.TaskId]; got.Lifecycle != "outcome_unknown" {
		t.Fatalf("the task left at work: %+v", got)
	}
}
