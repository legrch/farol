package turn

import (
	"context"
	"fmt"
	"math"
	"testing"
)

func TestChatComputerIndependentConversationsDoNotReuseParticipant(t *testing.T) {
	f := newChatFixture(t)
	participants := map[string]bool{}
	tasks := map[string]bool{}
	for n := 0; n < 5; n++ {
		h, err := f.ingress.create(context.Background(), fmt.Sprintf("create-%d", n), chatInput(true))
		if err != nil {
			t.Fatal(err)
		}
		if participants[h.Binding.ParticipantId] || h.Binding.ParticipantId == h.Binding.OwnerId || tasks[h.Binding.TaskId] {
			t.Fatal("independent conversation reused a Computer participant", h.Binding)
		}
		participants[h.Binding.ParticipantId] = true
		tasks[h.Binding.TaskId] = true
	}
	if f.physical.sends != 0 || len(f.journal.entries) != 10 {
		t.Fatal("admission dispatched browser or lost journal")
	}
}

func TestChatComputerFollowupPreservesTaskParticipant(t *testing.T) {
	f := newChatFixture(t)
	first := f.start(t, "create-first", chatInput(true))
	result := f.finish(t, first)
	next := chatInput(true)
	next.PreviousHandle = &first.ID
	next.Prompt = "Same conversation follow-up"
	second := f.start(t, "create-follow", next)
	again := f.finish(t, second)
	if first.Binding.TaskID != second.Binding.TaskID || first.Binding.ParticipantID != second.Binding.ParticipantID || first.Binding.TurnID == second.Binding.TurnID || second.Binding.TurnGeneration != 2 || result.ConversationID != again.ConversationID || f.physical.sends != 2 {
		t.Fatal("follow-up lost owned identity", first.Binding, second.Binding)
	}
	retained, err := first.Conversation.Result(context.Background())
	if err != nil || retained.Text != result.Text || f.physical.sends != 2 {
		t.Fatal("historical result changed or sent again", err)
	}
}

func TestChatFollowRefusesATurnGenerationThatCannotAdvance(t *testing.T) {
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "overflow-start")
	id := started.Handle.HandleId
	h := f.owned(t, started.Handle)
	h.Binding.TurnGeneration = math.MaxUint64
	f.ingress.Retain(id, h.Binding, h.Conversation, nil)
	writes := len(f.journal.entries)
	out, err := f.ingress.create(context.Background(), "overflow-follow", chatStartFollowInput(started, started.Handle))
	if out != nil || err == nil || err.Error() != "chat_previous_handle_refused" || len(f.journal.entries) != writes {
		t.Fatal("generation overflow was admitted", out, err)
	}
}

func TestChatFollowRefusesAnotherSession(t *testing.T) {
	f := newChatFixture(t)
	first, err := f.ingress.create(context.Background(), "other-session-first", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	next := chatInput(false)
	next.PreviousHandle = &first.HandleId
	next.SessionId = "another-session"
	writes := len(f.journal.entries)
	out, err := f.ingress.create(context.Background(), "other-session-follow", next)
	if out != nil || err == nil || err.Error() != "chat_previous_handle_refused" || len(f.journal.entries) != writes || f.retained() != 1 {
		t.Fatal(out, err)
	}
}
