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
	entries := Entries(lookup(func(handle string) (conversationct.Turn, error) {
		switch handle {
		case "live":
			return conversationct.Turn{ID: handle, Binding: binding, Conversation: live}, nil
		case "idle":
			return conversationct.Turn{ID: handle, Binding: binding}, nil
		}
		return conversationct.Turn{}, missing
	}))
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

type lookup func(string) (conversationct.Turn, error)

func (l lookup) Get(id string) (conversationct.Turn, error) { return l(id) }

func TestRetainedAndEntriesUseTheSameChatLookup(t *testing.T) {
	missing := errors.New("unknown turn")
	handle := new(conversationct.Handle)
	get := func(id string) (conversationct.Turn, error) {
		if id != "known" {
			return conversationct.Turn{}, missing
		}
		return conversationct.Turn{ID: id, Binding: conversationct.Binding{TurnID: "turn"}, Conversation: handle}, nil
	}
	chats, entries := Retained(lookup(get)), Entries(lookup(get))
	if _, err := chats("missing"); err != missing {
		t.Fatal(err)
	}
	if _, err := entries("missing"); err != missing {
		t.Fatal(err)
	}
	chat, err := chats("known")
	if err != nil || chat.Binding.TurnID != "turn" || chat.Admission == nil {
		t.Fatal(chat, err)
	}
	entry, err := entries("known")
	if err != nil || entry.ID != "known" || entry.Binding != chat.Binding || entry.Conversation != handle {
		t.Fatal(entry, err)
	}
}
