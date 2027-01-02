package task

import "testing"

func TestOnlyAnUnresolvedStartCanRelease(t *testing.T) {
	var row Task
	row.binding.Provider = Codex
	row.admission.Binding = AdmissionBinding{
		OwnerID:       "owner",
		SessionID:     "session",
		ParticipantID: "participant",
		TaskID:        "task",
		TurnID:        "turn",
		TaskEpoch:     1,
	}
	thread := Reference{ThreadID: "thread"}
	row.run.Lifecycle = Unknown
	if !row.Releasable(Create, thread) || row.Releasable(Create, Reference{}) || row.Releasable(Create, Reference{
		ThreadID: "thread",
		TurnID:   "known",
	}) {
		t.Fatal("wrong create evidence")
	}
	row.run.Lifecycle = Completed
	if !row.Releasable(Continue, Reference{}) {
		t.Fatal("unresolved continuation")
	}
	row.run.Lifecycle = Running
	for _, action := range []Action{Create, Continue, Message, Cancel, Resume} {
		if row.Releasable(action, thread) {
			t.Fatal(action)
		}
	}
	row.run.Lifecycle = Unknown
	row.parent = Parent{
		ThreadID: "chat",
		TurnID:   "turn",
	}
	if row.Releasable(Create, thread) {
		t.Fatal("chat task")
	}
}
