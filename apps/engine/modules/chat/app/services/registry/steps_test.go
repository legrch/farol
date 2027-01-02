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
	query := StepsQuery{conversation.Command{
		Verb:     conversation.CloseTask,
		Task:     "a",
		Writable: true,
	}}

	// Before an open no task is held, and the command's own facts still refuse.
	_, err := w.s.Steps(background, query)
	refused(t, err, domain.ErrConversationMissing)
	_, err = w.s.Steps(background, StepsQuery{conversation.Command{
		Verb:   conversation.CloseTask,
		Task:   "a",
		Closed: true,
	}})
	refused(t, err, domain.ErrOperationPending)
	if w.disk.loads != 0 {
		t.Fatal("a judgement touched the disk")
	}

	must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
	result := must[*StepsResult](t)(w.s.Steps(background, query))
	want := []conversation.Step{conversation.RemoveStep, conversation.ContextStep, conversation.RouteStep}
	if !slices.Equal(result.Steps, want) || w.disk.saves != 0 {
		t.Fatalf("%v, saves %d", result.Steps, w.disk.saves)
	}
}

func TestCreateRequiresBothTheObservedAndCurrentReadiness(t *testing.T) {
	w := opened(t)
	query := StepsQuery{conversation.Command{
		Verb:     conversation.CreateTask,
		Writable: true,
		Page:     true,
	}}
	for _, observed := range []bool{false, true} {
		query.Command.Ready = observed
		for _, current := range []bool{false, true} {
			w.s.parts.Ready = func(context.Context) bool { return current }
			got, err := w.s.Steps(background, query)
			if observed && current {
				if err != nil || got == nil || len(got.Steps) != 0 {
					t.Fatal(got, err)
				}
			} else {
				refused(t, err, domain.ErrUnverified)
			}
		}
	}
	w.s.parts.Ready = nil
	_, err := w.s.Steps(background, query)
	refused(t, err, domain.ErrUnverified)
}
