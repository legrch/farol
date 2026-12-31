package conversation_test

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/model"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

func sharedTurns(t *testing.T) (*conversation.Facade, *turn.Service, *conversation.Turns, *browser, conversation.Input) {
	t.Helper()
	_, _, input := fixture(t)
	b := &browser{}
	s, err := lifecycle.New(context.Background(), domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, lifecycle.Dependencies{Gate: gate.New(), Journal: &journal{}, Browser: b, Results: &results{}, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	facade, service, turns := turnsOver(t, s)
	return facade, service, turns, b, input
}

// turnsOver is the facade and the service of the live turns of one Chat owner.
func turnsOver(t *testing.T, s *lifecycle.Service) (*conversation.Facade, *turn.Service, *conversation.Turns) {
	t.Helper()
	service, err := turn.New(turn.Dependencies{Conversations: lifecycle.NewConversations(s), ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", Resolver: selection.New(nil), Owners: approval.Owners{}, Consent: consent.New(model.Browser{}), Clock: systemclock.System{}, NewID: envelope.NewID, Gate: gate.New()})
	if err != nil {
		t.Fatal(err)
	}
	return conversation.New(lifecycle.For(s)), service, conversation.NewTurns(turn.Registry{Turns: service})
}

func mustPromote(t *testing.T, f *conversation.Facade, input conversation.Input) *conversation.Handle {
	t.Helper()
	ctx := context.Background()
	admitted, err := f.AdmitReadIntent(ctx, input.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	live, err := promote(ctx, f, admitted, input)
	if err != nil {
		t.Fatal(err)
	}
	return live
}

func mustRetain(t *testing.T, turns *conversation.Turns, id string, binding conversation.Binding, live *conversation.Handle, before func(context.Context) error) {
	t.Helper()
	if err := turns.Retain(context.Background(), id, binding, live, before); err != nil {
		t.Fatal(err)
	}
}

// A turn that the facade admitted is sent by the registry's owner, after its
// check.
func TestARetainedTurnIsTheOneTheRegistrySends(t *testing.T) {
	facade, service, turns, b, input := sharedTurns(t)
	ctx := context.Background()
	live := mustPromote(t, facade, input)
	checked := 0
	mustRetain(t, turns, "handle", input.Binding, live, func(context.Context) error { checked++; return nil })
	if next, err := service.Next(ctx, turn.NextCommand{DeadlineMillis: 100}); err != nil || next.Handle != "handle" {
		t.Fatal(next, err)
	}
	if _, err := service.Send(ctx, turn.SendCommand{Handle: "handle", DeadlineMillis: 100}); err != nil || checked != 1 || b.sends != 1 {
		t.Fatal(err, checked, b.sends)
	}
}

func TestAnUnknownOrAbsentTurnIsRefused(t *testing.T) {
	_, service, turns, _, input := sharedTurns(t)
	ctx := context.Background()
	if _, err := service.State(ctx, turn.StateQuery{Handle: "none"}); err == nil || err.Error() != "chat_handle_refused" {
		t.Fatal(err)
	}
	for _, absent := range []*conversation.Handle{nil, {}} {
		if err := turns.Retain(ctx, "absent", input.Binding, absent, nil); err != turn.ErrHandleRefused {
			t.Fatal(err)
		}
		if _, err := service.State(ctx, turn.StateQuery{Handle: "absent"}); err != turn.ErrHandleRefused {
			t.Fatal(err)
		}
	}
}

func TestCrossedConversationCannotPublishOrReplaceATurn(t *testing.T) {
	facade, service, turns, browser, input := sharedTurns(t)
	ctx := context.Background()
	other := input
	other.Binding.TaskID, other.Binding.TurnID, other.Binding.OperationID = "task-b", "turn-b", "operation-b"
	b := mustPromote(t, facade, other)
	a := mustPromote(t, facade, input)
	mustRetain(t, turns, "original", input.Binding, a, nil)
	for _, id := range []string{"original", "crossed"} {
		if err := turns.Retain(ctx, id, input.Binding, b, nil); err != turn.ErrHandleRefused {
			t.Error("crossed registration succeeded", id)
		}
	}
	if got, err := service.State(ctx, turn.StateQuery{Handle: "original"}); err != nil || got.State.Binding.TurnID != input.Binding.TurnID {
		t.Error("original entry lost", got, err)
	}
	if _, err := service.Send(ctx, turn.SendCommand{Handle: "crossed", DeadlineMillis: 100}); err != turn.ErrHandleRefused || browser.sends != 0 {
		t.Error("send reached a conversation", err, browser.sends)
	}
	if frames, err := service.Events(ctx, turn.EventsQuery{Handle: "crossed"}); err != turn.ErrHandleRefused || frames != nil {
		t.Error("read reached a conversation", frames, err)
	}
	if _, err := service.AcknowledgeFrame(ctx, turn.AcknowledgeFrameCommand{Handle: "crossed", Sequence: 1}); err != turn.ErrHandleRefused {
		t.Error("frame acknowledgement reached a conversation", err)
	}
	if _, err := service.Acknowledge(ctx, turn.AcknowledgeCommand{Handle: "crossed", ResultID: "result"}); err != turn.ErrHandleRefused {
		t.Error("result acknowledgement reached a conversation", err)
	}
}
