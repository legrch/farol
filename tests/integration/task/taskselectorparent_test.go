package task_test

import (
	"context"
	"testing"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	"github.com/legrch/farol/tests/support/taskfixture"
)

func TestTaskSelectorCannotSubstituteAnotherActiveChatTask(t *testing.T) {
	for _, endOriginal := range []bool{false, true} {
		name := "original-active"
		if endOriginal {
			name = "original-ended"
		}
		t.Run(name, func(t *testing.T) {
			s, f, h, g := taskSelectorSetup(t, false)
			ctx := context.Background()
			if _, err := g.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "original parent task"}); err != nil {
				t.Fatal(err)
			}
			f.task.Pipe.Complete("turn-1")
			if _, err := g.Observe(ctx); err != nil {
				t.Fatal(err)
			}
			if endOriginal {
				if err := f.chat.end(f.parent); err != nil {
					t.Fatal(err)
				}
			}
			f.chat.physical.distinctViews = true
			other := f.chat.start(t, "unrelated-parent", chatComputerInput(true))
			if other.Binding.TaskID == f.parent.Binding.TaskID || other.Binding.ParticipantID == f.parent.Binding.ParticipantID {
				t.Fatal("fixture did not create an independent Chat task")
			}
			routes := f.profile.retained().Routes
			next, err := s.ContinueCodex(ctx, *h, "create", other.ID)
			if next != nil && err == nil {
				// Demonstrate the downstream physical consequence in the original
				// controlled provider; this is not an installed/live operation.
				follow, sendErr := s.surface.handles[next.HandleId].Continue(ctx, "foreign-follow", taskfixture.TaskIngressContinueRequest{DispatchID: "create", Message: "must never use unrelated Chat authority"})
				t.Fatalf("foreign Chat task selected: receipt=%+v error=%v threadStarts=%d turnStarts=%d", follow, sendErr, f.task.Pipe.Count("thread/start"), f.task.Pipe.Count("turn/start"))
			}
			if f.profile.retained().Routes != routes || len(s.surface.handles) != 1 || f.task.Pipe.Count("thread/start") != 1 || f.task.Pipe.Count("turn/start") != 1 {
				t.Fatal("foreign parent changed scope or provider effects")
			}
		})
	}
}

func TestTaskSelectorAcceptsFreshTurnOfOriginalChatTask(t *testing.T) {
	s, f, h, g := taskSelectorSetup(t, false)
	ctx := context.Background()
	created, err := g.Create(ctx, "create", taskfixture.TaskIngressCreateRequest{Message: "first coding task turn"})
	if err != nil {
		t.Fatal(err)
	}
	f.task.Pipe.Complete("turn-1")
	if _, err := g.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	f.chat.finish(t, f.parent)
	input := chatComputerInput(true)
	input.PreviousHandle = &f.parent.ID
	parent := f.chat.start(t, "parent-follow", input)
	if parent.Binding.TaskID != f.parent.Binding.TaskID || parent.Binding.ParticipantID != f.parent.Binding.ParticipantID || parent.Binding.TurnID == f.parent.Binding.TurnID || parent.Binding.TurnGeneration != f.parent.Binding.TurnGeneration+1 {
		t.Fatal("fixture did not follow the original Chat task")
	}
	next, err := s.ContinueCodex(ctx, *h, "create", parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	follow, err := s.surface.handles[next.HandleId].Continue(ctx, "follow", taskfixture.TaskIngressContinueRequest{DispatchID: "create", Message: "same Chat and coding thread"})
	if err != nil || follow.Receipt.State != controlct.Known || follow.Receipt.Reference.ThreadID != created.Receipt.Reference.ThreadID || follow.Receipt.Reference.TurnID != "turn-2" || f.task.Pipe.Count("thread/start") != 1 || f.task.Pipe.Count("turn/start") != 2 {
		t.Fatal("valid parent continuation was lost", follow, err)
	}
}
