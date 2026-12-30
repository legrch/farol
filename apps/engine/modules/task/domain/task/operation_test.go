package task

import "testing"

func TestContinuationRequiresSettledRunAndFreshAdmission(t *testing.T) {
	old := AdmissionBinding{"owner", "session", "task", 1, "participant", "first"}
	next := old
	next.TaskEpoch++
	next.TurnID = "second"
	current := Task{Admission: ExecutionAdmission{Binding: old, State: AdmissionClosed}}
	for _, state := range []Lifecycle{Running, Unknown, NeedsInput, Refused, Completed, Failed, Interrupted} {
		current.Lifecycle = state
		if current.CanAdvance(next, "") != (state == Completed || state == Failed || state == Interrupted) || current.CanAdvance(next, "pending") || current.CanAdvance(old, "") {
			t.Fatal(state)
		}
	}
	current.Admission.State = AdmissionActive
	if current.CanAdvance(next, "") {
		t.Fatal("advanced an active admission")
	}
}
