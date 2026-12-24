package relay

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

func unavailable() error { return errors.New("unavailable") }

func published() conversation.Binding {
	return conversation.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 2}
}

func TestSelectKeepsTheHandleIdentityAndRegistryRefusal(t *testing.T) {
	handles := map[string]*conversation.Handle{"one": new(conversation.Handle), "two": new(conversation.Handle)}
	refusal := errors.New("chat_handle_refused")
	chat := New(func(id string) (conversation.Binding, *conversation.Handle, error) {
		live, ok := handles[id]
		if !ok {
			return conversation.Binding{}, nil, refusal
		}
		return published(), live, nil
	}, unavailable)
	if turn, err := chat.Select("other"); turn != nil || err != refusal {
		t.Fatal(turn, err)
	}
	first, err := chat.Select("one")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := chat.Select("one")
	second, _ := chat.Select("two")
	if first.Conversation() != again.Conversation() || first.Conversation() == second.Conversation() || first.Conversation() != peer.RelayConversation(handles["one"]) {
		t.Fatal("identity is not the handle")
	}
	want := peer.IntentBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 2}
	if first.Binding() != want {
		t.Fatal(first.Binding())
	}
}
