package turn

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
)

// Counters beyond the JSON number range cross the wire exactly.
func TestBindingKeepsEveryFieldAndExactCounters(t *testing.T) {
	got := wireBinding(conversation.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 9007199254740993, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 18446744073709551615})
	want := wire.ChatTurnBinding{ProfileId: "profile", BackendGeneration: "backend", OwnerId: "owner", SessionId: "session", TaskId: "task", TaskEpoch: "9007199254740993", ParticipantId: "participant", TurnId: "turn", OperationId: "operation", TurnGeneration: "18446744073709551615"}
	if got != want {
		t.Fatalf("%+v", got)
	}
}
