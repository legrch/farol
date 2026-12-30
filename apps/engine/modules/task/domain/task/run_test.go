package task

import "testing"

func TestRunBelongsToLaunchAndKeepsItsOwnResult(t *testing.T) {
	intent := Intent{OperationID: "first", TaskID: "assignment", Binding: Binding{Provider: Codex}, Action: Create}
	answer := Receipt{State: Known, Reference: Reference{ThreadID: "thread", TurnID: "one"}, Lifecycle: Completed, Result: "first answer"}
	first, err := intent.Launch(answer)
	if err != nil || first.DispatchID != "first" {
		t.Fatal(first, err)
	}
	intent.Action, intent.OperationID, intent.Expected = Continue, "second", first.Reference
	if _, err := intent.Launch(answer); err != ErrIdentity {
		t.Fatal("reopened the first run", err)
	}
	answer.Reference.TurnID, answer.Lifecycle, answer.Result = "two", Running, ""
	second, err := intent.Launch(answer)
	if err != nil || second.DispatchID != "second" || second.Result != "" || first.Result != "first answer" {
		t.Fatal(first, second, err)
	}
	intent.Action = Message
	if _, err := intent.Launch(answer); err != ErrInvalid {
		t.Fatal("message created a run", err)
	}
}
