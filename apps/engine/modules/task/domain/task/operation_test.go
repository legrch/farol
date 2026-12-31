package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestContinuationRequiresSettledRunAndFreshAdmission(t *testing.T) {
	old := AdmissionBinding{"owner", "session", "task", 1, "participant", "first"}
	next := old
	next.TaskEpoch++
	next.TurnID = "second"
	current := Task{admission: ExecutionAdmission{Binding: old, State: AdmissionClosed}}
	for _, state := range []Lifecycle{Running, Unknown, NeedsInput, Refused, Completed, Failed, Interrupted} {
		current.run.Lifecycle = state
		if current.CanAdvance(next, "") != (state == Completed || state == Failed || state == Interrupted) || current.CanAdvance(next, "pending") || current.CanAdvance(old, "") {
			t.Fatal(state)
		}
	}
	current.admission.State = AdmissionActive
	if current.CanAdvance(next, "") {
		t.Fatal("advanced an active admission")
	}
}

func TestClaudeNeverInventsProviderTurnIdentity(t *testing.T) {
	create := Operation{intent: Intent{Action: Create, Binding: Binding{Provider: Claude}}}
	invented := Receipt{State: Known, Reference: Reference{SessionID: "session", TurnID: "invented-turn"}}
	if err := create.CheckReceipt(Reference{}, invented); err != domain.ErrIdentity {
		t.Fatal(err)
	}
}

func TestClaudeCancelNeedsExplicitCapabilityAndSameInvocation(t *testing.T) {
	at := Reference{SessionID: "session", InvocationID: "create-1"}
	running := Task{id: "task", binding: Binding{Provider: Claude}, run: Run{Reference: at, Lifecycle: Running}}
	if running.Allows(Cancel, Capabilities{Create: true, Resume: true}) || !running.Allows(Cancel, Capabilities{Cancel: true}) {
		t.Fatal("cancel without its capability")
	}
	cancel := Operation{prepared: running, intent: Intent{Action: Cancel, Binding: running.binding, Expected: at}}
	other := at
	other.InvocationID = "another"
	for reference, want := range map[Reference]error{at: nil, other: domain.ErrIdentity} {
		next, err := cancel.Apply(Receipt{State: Known, Reference: reference, Lifecycle: Running, CancelRequested: true})
		if err != want || next.run.CancelRequested != (want == nil) {
			t.Fatal(reference, next, err)
		}
	}
}
