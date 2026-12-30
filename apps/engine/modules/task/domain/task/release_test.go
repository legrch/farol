package task

import "testing"

func TestOnlyAnUnresolvedStartCanRelease(t *testing.T) {
	var row Task
	row.Binding.Provider = Codex
	row.Admission.Binding = AdmissionBinding{OwnerID: "owner", SessionID: "session", ParticipantID: "participant", TaskID: "task", TurnID: "turn", TaskEpoch: 1}
	thread := Reference{ThreadID: "thread"}
	row.Lifecycle = Unknown
	if !row.Releasable(Create, thread) || row.Releasable(Create, Reference{}) || row.Releasable(Create, Reference{ThreadID: "thread", TurnID: "known"}) {
		t.Fatal("wrong create evidence")
	}
	row.Lifecycle = Completed
	if !row.Releasable(Continue, Reference{}) {
		t.Fatal("unresolved continuation")
	}
	row.Lifecycle = Running
	for _, action := range []Action{Create, Continue, Message, Cancel, Resume} {
		if row.Releasable(action, thread) {
			t.Fatal(action)
		}
	}
	row.Lifecycle = Unknown
	row.Parent = Parent{ThreadID: "chat", TurnID: "turn"}
	if row.Releasable(Create, thread) {
		t.Fatal("chat task")
	}
}
