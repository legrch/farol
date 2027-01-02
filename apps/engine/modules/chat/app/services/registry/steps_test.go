package registry

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestStepsJudgesOverTheCommittedTasksAndWritesNothing(t *testing.T) {
	w := fresh(t)
	w.disk.put(stored(record("a", conversation.Idle)))
	query := ReadTaskStepsQuery{conversation.Command{
		Verb:     conversation.CloseTask,
		Task:     "a",
		Writable: true,
	}}

	// Before an open no task is held, and the command's own facts still refuse.
	_, err := w.s.ReadTaskSteps(background, query)
	refused(t, err, domain.ErrConversationMissing)
	_, err = w.s.ReadTaskSteps(background, ReadTaskStepsQuery{conversation.Command{
		Verb:   conversation.CloseTask,
		Task:   "a",
		Closed: true,
	}})
	refused(t, err, domain.ErrOperationPending)
	if w.disk.loads != 0 {
		t.Fatal("a judgement touched the disk")
	}

	must[*OpenRegistryResult](t)(w.s.OpenRegistry(background, OpenRegistryCommand{}))
	result := must[*ReadTaskStepsResult](t)(w.s.ReadTaskSteps(background, query))
	want := []conversation.Step{conversation.RemoveStep, conversation.ContextStep, conversation.RouteStep}
	if !slices.Equal(result.Steps, want) || w.disk.saves != 0 {
		t.Fatalf("%v, saves %d", result.Steps, w.disk.saves)
	}
}

func TestCreateRequiresBothTheObservedAndCurrentReadiness(t *testing.T) {
	w := opened(t)
	query := ReadTaskStepsQuery{conversation.Command{
		Verb:     conversation.CreateTask,
		Writable: true,
		Page:     true,
	}}
	for _, observed := range []bool{false, true} {
		query.Command.Ready = observed
		for _, current := range []bool{false, true} {
			w.s.parts.Setup = taskSetup(func(context.Context) bool { return current })
			got, err := w.s.ReadTaskSteps(background, query)
			if observed && current {
				if err != nil || got == nil || len(got.Steps) != 0 {
					t.Fatal(got, err)
				}
			} else {
				refused(t, err, domain.ErrUnverified)
			}
		}
	}
}
