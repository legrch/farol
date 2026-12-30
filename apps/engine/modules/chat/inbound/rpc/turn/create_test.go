package turn

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestChatComputerIndependentConversationsDoNotReuseParticipant(t *testing.T) {
	f := newChatFixture(t)
	participants := map[string]bool{}
	tasks := map[string]bool{}
	for n := 0; n < 5; n++ {
		h, err := f.create(context.Background(), fmt.Sprintf("create-%d", n), chatInput(true))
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
	first := f.admitted(t, "create-first", chatInput(true))
	result := f.finish(t, first)
	next := chatInput(true)
	next.PreviousHandle = &first.ID
	next.Prompt = "Same conversation follow-up"
	second := f.admitted(t, "create-follow", next)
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
	binding := h.Binding
	binding.TaskID, binding.TurnID, binding.OperationID = "overflow-task", "overflow-turn", "overflow"
	binding.TurnGeneration = math.MaxUint64
	live, err := f.facade.Create(context.Background(), published(t, binding))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.shared.Retain(id, binding, live, nil); err != turnsvc.ErrHandleRefused {
		t.Fatal("an existing handle accepted another generation")
	}
	// Give the overflow fixture its own handle so the follow actually sees it.
	previous := started.Handle
	previous.HandleId = "overflow-handle"
	if held, err := f.shared.Retain(previous.HandleId, binding, live, nil); err != nil || held.Binding != binding {
		t.Fatal("the overflow fixture was not retained")
	}
	writes := len(f.journal.entries)
	out, err := f.create(context.Background(), "overflow-follow", chatStartFollowInput(started, previous))
	if out != nil || err == nil || err.Error() != "chat_previous_handle_refused" || len(f.journal.entries) != writes {
		t.Fatal("generation overflow was admitted", out, err)
	}
}

func TestChatFollowRefusesAnotherSession(t *testing.T) {
	f := newChatFixture(t)
	first, err := f.create(context.Background(), "other-session-first", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	next := chatInput(false)
	next.PreviousHandle = &first.HandleId
	next.SessionId = "another-session"
	writes := len(f.journal.entries)
	out, err := f.create(context.Background(), "other-session-follow", next)
	if out != nil || err == nil || err.Error() != "chat_previous_handle_refused" || len(f.journal.entries) != writes || f.retained() != 1 {
		t.Fatal(out, err)
	}
}

// refusing admits a turn and says of itself that it did not.
type refusing struct {
	capability.Conversations
	cause error
}

func (r refusing) Create(ctx context.Context, in domainconversation.Input) (capability.LiveConversation, error) {
	live, err := r.Conversations.Create(ctx, in)
	if err != nil {
		return nil, err
	}
	return live, r.cause
}

// A failure that would refuse another call leaves this one unknown: its turn is
// there, and the operation ID is spent.
func TestAFailedAdmissionStaysUnknownOnTheWire(t *testing.T) {
	for name, cause := range map[string]error{"refusal": refused("chat_start_invalid"), "handle": turnsvc.ErrHandleRefused} {
		t.Run(name, func(t *testing.T) {
			f := newChatFixture(t, func(parts *turnsvc.Dependencies) {
				parts.Conversations = refusing{parts.Conversations, fmt.Errorf("wrapped: %w", cause)}
			})
			out, err := f.call(t, "chat.conversation.create", "operation", chatInput(false))
			if out != nil || !errors.Is(err, cause) || f.retained() != 1 || f.claimed() != 1 {
				t.Fatal(out, err, f.retained(), f.claimed())
			}
			writes := len(f.journal.entries)
			if out, err := f.call(t, "chat.conversation.create", "operation", chatInput(false)); out != nil || err == nil || f.retained() != 1 || len(f.journal.entries) != writes {
				t.Fatal("a spent operation admitted another turn", out, err)
			}
		})
	}
}

// The turn may exist after a failed admission, so a previous handle that names no
// turn leaves the call unknown, unlike every other call with such a handle.
func TestAnUnknownPreviousHandleLeavesCreateUnknown(t *testing.T) {
	f := newChatFixture(t)
	missing := "missing-previous"
	in := chatInput(false)
	in.PreviousHandle = &missing
	if out, err := f.call(t, "chat.conversation.create", "operation", in); out != nil || err == nil || err.Error() != "chat_previous_handle_refused" {
		t.Fatal(out, err)
	}
}

func TestCreateAnswersTheExactHandle(t *testing.T) {
	f := newChatFixture(t)
	out, err := f.call(t, "chat.conversation.create", "exact", chatInput(false))
	got := decoded[wire.ChatHandle](t, out, err)
	b := got.Binding
	want := `{"handleId":"` + got.HandleId + `","binding":{"profileId":"profile","backendGeneration":"backend","ownerId":"owner","sessionId":"session","taskId":"` + b.TaskId + `","taskEpoch":"1","participantId":"` + b.ParticipantId + `","turnId":"` + b.TurnId + `","operationId":"exact","turnGeneration":"1"}}`
	if string(out.Data) != want {
		t.Fatal(string(out.Data))
	}
}

// An operation ID that the desktop cannot have minted admits nothing.
func TestCreateAndStartRefuseAnUnusableOperation(t *testing.T) {
	f := newChatStartFixture(t)
	for name, body := range map[string]any{"create": chatInput(false), "start": chatStartInput()} {
		out, err := f.call(t, "chat.conversation."+name, " ", body)
		if out != nil || err == nil || err.Error() != "chat_ingress_refused" || f.claimed() != 0 || len(f.journal.entries) != 0 {
			t.Fatal(name, out, err)
		}
	}
}
