package parent

import (
	"errors"
	"testing"

	chatct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	conversationct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestChatsProjectsTheRetainedTurnAndDefersItsOwner(t *testing.T) {
	binding := conversationct.Binding{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 3}
	missing, broken := errors.New("unknown handle"), errors.New("owner unavailable")
	admissions := 0
	var admissionErr error
	chats := Chats(func(handle string) (Turn, error) {
		if handle != "handle" {
			return Turn{}, missing
		}
		return Turn{Binding: binding, Admission: func() (*chatct.Current, error) {
			admissions++
			return nil, admissionErr
		}}, nil
	})
	if _, err := chats("other"); err != missing {
		t.Fatal(err)
	}
	chat, err := chats("handle")
	want := peerport.ProfileChatBinding{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 3}
	if err != nil || chat.Binding != want || admissions != 0 {
		t.Fatal("lookup composed the owner", chat.Binding, err)
	}
	admissionErr = broken
	if peer, err := chat.Admission(); peer != nil || err != broken {
		t.Fatal(err)
	}
	admissionErr = nil
	join, err := chat.Admission()
	if err != nil || admissions != 2 {
		t.Fatal(err)
	}
	// No owner means no parent handle at all, not a typed nil one.
	if peer, err := join(task.Parent{ThreadID: "thread", TurnID: "parent-turn"}); peer != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(peer, err)
	}
	owner := &chatct.Current{}
	present := Chats(func(string) (Turn, error) {
		return Turn{Binding: binding, Admission: func() (*chatct.Current, error) { return owner, nil }}, nil
	})
	chat, err = present("handle")
	if err != nil {
		t.Fatal(err)
	}
	join, err = chat.Admission()
	if err != nil {
		t.Fatal(err)
	}
	if peer, err := join(task.Parent{}); peer != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatal(peer, err)
	}
	selected := task.Parent{ThreadID: "thread", TurnID: "parent-turn"}
	handle, err := join(selected)
	if err != nil {
		t.Fatal(err)
	}
	peer, ok := handle.(*Peer)
	if !ok || peer.selected != (Selection{Parent: selected, Binding: Binding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", TurnID: "turn"}}) {
		t.Fatal("parent selected over another turn", handle)
	}
}

func TestEntriesKeepTheConversationObjectAndEveryBindingField(t *testing.T) {
	binding := conversationct.Binding{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 3}
	live, missing := &conversationct.Handle{}, errors.New("unknown handle")
	entries := Entries(func(handle string) (Entry, error) {
		switch handle {
		case "live":
			return Entry{ID: handle, Binding: binding, Conversation: live}, nil
		case "idle":
			return Entry{ID: handle, Binding: binding}, nil
		}
		return Entry{}, missing
	})
	want := peerport.ProfileChatBinding{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 3}
	got, err := entries("live")
	if err != nil || got.ID != "live" || got.Binding != want || got.Conversation != any(live) {
		t.Fatal(got, err)
	}
	if got, err = entries("idle"); err != nil || got.Conversation != nil {
		t.Fatal("absent conversation read as present", got, err)
	}
	if got, err = entries("other"); err != missing || got != (peerport.WorkflowChat{}) {
		t.Fatal(got, err)
	}
}
