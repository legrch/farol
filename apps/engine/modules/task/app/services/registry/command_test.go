package registry

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func TestStepsJudgesOverTheCommittedTasksAndWritesNothing(t *testing.T) {
	w := fresh(t)
	w.disk.put(stored(record("a", registry.Idle)))
	query := StepsQuery{registry.Command{Verb: registry.CloseTask, Task: "a", Writable: true}}

	// Before an open no task is held, and the command's own facts still refuse.
	_, err := w.s.Steps(background, query)
	refused(t, err, registry.ErrMissing)
	_, err = w.s.Steps(background, StepsQuery{registry.Command{Verb: registry.CloseTask, Task: "a", Closed: true}})
	refused(t, err, registry.ErrPending)
	if w.disk.loads != 0 {
		t.Fatal("a judgement touched the disk")
	}

	must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
	result := must[*StepsResult](t)(w.s.Steps(background, query))
	want := []registry.Step{registry.RemoveStep, registry.InputStep, registry.ContextStep, registry.RouteStep}
	if !slices.Equal(result.Steps, want) || w.disk.saves != 0 {
		t.Fatalf("%v, saves %d", result.Steps, w.disk.saves)
	}
}
