package turn

import "testing"

func TestDeliveryRequiresTheWholeAdmission(t *testing.T) {
	b := TurnBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session",
		TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 1}
	if !b.Valid() {
		t.Fatal("complete admission refused")
	}
	for _, field := range []*string{&b.ProfileID, &b.BackendGeneration, &b.OwnerID, &b.SessionID, &b.TaskID, &b.ParticipantID, &b.TurnID, &b.OperationID} {
		original := *field
		*field = ""
		if b.Valid() {
			t.Fatal("missing", original)
		}
		*field = original
	}
	b.TaskEpoch = 0
	if b.Valid() {
		t.Fatal("missing task epoch")
	}
	b.TaskEpoch, b.TurnGeneration = 1, 0
	if b.Valid() {
		t.Fatal("missing turn generation")
	}
}
