package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestOnlyAnotherKnownLaunchOfThisTaskOwnsACompleteReference(t *testing.T) {
	first := Intent{
		OperationID: "a",
		TaskID:      "assignment",
		Binding:     Binding{Provider: Codex},
		Action:      Create,
	}
	third := first
	third.OperationID, third.Action = "c", Continue
	ref := Reference{
		ThreadID: "thread",
		TurnID:   "one",
	}
	known := Receipt{
		State:     Known,
		Reference: ref,
		Lifecycle: Completed,
	}
	if !third.ReusesLaunch(ref, first, known) || first.ReusesLaunch(ref, first, known) {
		t.Fatal("wrong launch owner")
	}
	if third.ReusesLaunch(Reference{
		ThreadID: "thread",
		TurnID:   "three",
	}, first, known) ||
		third.ReusesLaunch(ref, first, Receipt{
			State:     Uncertain,
			Reference: ref,
		}) {
		t.Fatal("claimed a different or unknown turn")
	}
	partial := Reference{ThreadID: "thread"}
	if third.ReusesLaunch(partial, first, Receipt{
		State:     Known,
		Reference: partial,
	}) {
		t.Fatal("claimed the whole thread")
	}
	for _, action := range []Action{Message, Cancel, Deliver} {
		control := first
		control.Action = action
		if third.ReusesLaunch(ref, control, known) || control.ReusesLaunch(ref, third, known) {
			t.Fatal(action)
		}
	}
	first.TaskID = "another"
	if third.ReusesLaunch(ref, first, known) {
		t.Fatal("claimed another task's turn")
	}
}

func TestRunBelongsToLaunchAndKeepsItsOwnResult(t *testing.T) {
	intent := Intent{
		OperationID: "first",
		TaskID:      "assignment",
		Binding:     Binding{Provider: Codex},
		Action:      Create,
	}
	answer := Receipt{
		State: Known,
		Reference: Reference{
			ThreadID: "thread",
			TurnID:   "one",
		},
		Lifecycle: Completed,
		Result:    "first answer",
	}
	first, err := intent.Launch(answer)
	if err != nil || first.DispatchID != "first" {
		t.Fatal(first, err)
	}
	intent.Action, intent.OperationID, intent.Expected = Continue, "second", first.Reference
	if _, err := intent.Launch(answer); err != domain.ErrIdentity {
		t.Fatal("reopened the first run", err)
	}
	answer.Reference.TurnID, answer.Lifecycle, answer.Result = "two", Running, ""
	second, err := intent.Launch(answer)
	if err != nil || second.DispatchID != "second" || second.Result != "" || first.Result != "first answer" {
		t.Fatal(first, second, err)
	}
	intent.Action = Message
	if _, err := intent.Launch(answer); err != domain.ErrInvalid {
		t.Fatal("message created a run", err)
	}
}
