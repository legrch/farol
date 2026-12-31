package browser

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestTheBrowsersBindingNamesEveryPartOfTheTurns(t *testing.T) {
	identity := turn.Identity{ProfileID: "profile", OwnerID: "owner", SessionID: "session", TaskID: "task", TurnID: "turn", OperationID: "operation", Generation: 2}
	reservation := turn.Reservation{Identity: identity, Ordinal: 3, Generation: 4, BackendGeneration: "backend"}
	lease := Lease{Identity: RequestIdentity{ProfileID: "profile", OwnerID: "owner", SessionID: "session", TaskID: "task", TurnID: "turn", OperationID: "operation", TurnGeneration: 2}, BackendGeneration: "backend", SlotOrdinal: 3, SlotGeneration: 4}
	if got := LeaseOf(reservation); got != lease {
		t.Fatal(got)
	}
	for _, state := range []turn.ProviderState{turn.ProviderHome, turn.ProviderBound, ""} {
		bound := turn.Binding{Reservation: reservation, Document: turn.Document{ProviderState: state, ViewID: "view", ViewGeneration: 5, DocumentGeneration: 6, ConversationID: "conversation"}}
		want := Binding{ProviderState: ProviderState(state), Lease: lease, ViewID: "view", ViewGeneration: 5, DocumentGeneration: 6, ConversationID: "conversation"}
		if got := BindingOf(bound); got != want {
			t.Fatal(state, got)
		}
	}
}
