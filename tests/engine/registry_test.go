//go:build darwin || linux

package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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

// works admits a task whose page is seen at work.
func (e *engine) works(name string) wire.TaskRegistryTask {
	e.t.Helper()
	task := e.registers("admit", "admit-"+name, wire.Empty{})
	running := "running"
	seen := e.registers("observe", "observe-"+name, wire.TaskRegistryObserve{TaskId: task.TaskId, TurnId: task.TurnId, Activity: &running})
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
	e.ok("task.registry.open", wire.Empty{}, "open-tasks")
	cancelled, left := e.works("cancelled"), e.works("left")
	ticket := data[wire.TaskRegistryTicket](t, "TaskRegistryTicket", e.ok("task.registry.cancel",
		wire.TaskRegistryRef{TaskId: cancelled.TaskId, TurnId: cancelled.TurnId}, "cancel"))
	if done := e.registers("cancelled", "cancelled", wire.TaskRegistryCancelled{Ticket: ticket.Ticket, Result: "cancelled"}); done.Lifecycle != "cancelled" {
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

func TestRegistryDebt(t *testing.T) {
	for _, end := range []string{"later", "restart", "drain", "full"} {
		t.Run(end, func(t *testing.T) {
			fx := newFixture(t)
			e := fx.start(t)
			e.ok("task.registry.open", wire.Empty{}, "open")
			task := e.registers("admit", "admit", wire.Empty{})
			file := filepath.Join(fx.state, "live-tasks", "live-tasks.json")
			must(t, os.Chmod(file, 0644))
			running := "running"
			observe := wire.TaskRegistryObserve{TaskId: task.TaskId, TurnId: task.TurnId, Activity: &running}
			got := data[wire.TaskRegistryChange](t, "TaskRegistryChange", e.ok("task.registry.observe", observe, "running"))
			if got.Storage == nil || *got.Storage != "pending" || got.Task.Lifecycle != "outcome_unknown" {
				t.Fatal(got)
			}
			if end == "full" {
				if code := e.refused("task.registry.drain", wire.Empty{}, "quit"); code != "TASK_STATE_UNAVAILABLE" {
					t.Fatal(code)
				}
				must(t, os.Chmod(file, 0600))
				time.Sleep(1200 * time.Millisecond)
				if e.tasks()[task.TaskId].Lifecycle != "outcome_unknown" {
					t.Fatal("retry after drain")
				}
				return
			}
			if end == "restart" {
				e.kill(t)
			}
			must(t, os.Chmod(file, 0600))
			switch end {
			case "restart":
				e = fx.start(t)
				pages := []wire.TaskRegistryPage{{TaskId: task.TaskId, TurnId: task.TurnId, Activity: &running}}
				e.ok("task.registry.open", wire.TaskRegistryOpen{Pages: &pages}, "reopen")
			case "drain":
				e.ok("task.registry.drain", wire.Empty{}, "quit")
			case "later":
				until := time.Now().Add(5 * time.Second)
				for e.tasks()[task.TaskId].Lifecycle != "running" && time.Now().Before(until) {
					time.Sleep(100 * time.Millisecond)
				}
			}
			if e.tasks()[task.TaskId].Lifecycle != "running" {
				t.Fatal("report missing")
			}
			e.kill(t)
			next := fx.start(t)
			next.ok("task.registry.open", wire.Empty{}, "verify")
			if next.tasks()[task.TaskId].Lifecycle != "outcome_unknown" {
				t.Fatal("running was not stored")
			}
		})
	}
}
