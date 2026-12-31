package profile

import (
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The lifetime holds no more than maxTasks tasks and maxRoutes turns.
func TestHandoffHoldsRouteAndTaskBounds(t *testing.T) {
	f := newHandoffFixture(t)
	serve := func(id, turn string) error {
		scope := f.scope(id)
		scope.Turn.TurnID = turn
		f.gate.Lock()
		defer f.gate.Unlock()
		_, _, err := f.profile.serve(scope)
		return err
	}
	for n := range maxTasks {
		if err := serve("task-"+strconv.Itoa(n), "turn"); err != nil {
			t.Fatal(err)
		}
	}
	if err := serve("beyond", "turn"); err != task.ErrUnavailable {
		t.Fatal("a task beyond the bound", err)
	}
	for n := maxTasks; n < maxRoutes; n++ {
		if err := serve("task-0", "turn-"+strconv.Itoa(n)); err != nil {
			t.Fatal(err)
		}
	}
	if err := serve("task-0", "overflow"); err != task.ErrUnavailable {
		t.Fatal("a turn beyond the bound", err)
	}
	if got := f.retained(t); got.Tasks != 1024 || got.Routes != 4096 {
		t.Fatal("bounds changed", got.Tasks, got.Routes)
	}
}
