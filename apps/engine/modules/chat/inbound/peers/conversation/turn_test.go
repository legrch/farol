package conversation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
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
	service, err := turn.New(turn.Dependencies{Conversations: lifecycle.NewConversations(s), ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", Resolver: selection.New(nil), Owners: approval.Owners{}, Consent: consent.New(model.Browser{}), Clock: systemclock.System{}, NewID: envelope.NewID, Gate: gate.New()})
	if err != nil {
		t.Fatal(err)
	}
	facade := conversation.New(s)
	return facade, service, conversation.NewTurns(facade, turn.Registry{Turns: service}), b, input
}

// A turn that the facade admitted is sent by the registry's owner, after its
// check, and its consumers get the very handle that was retained.
func TestARetainedTurnIsTheOneTheRegistrySends(t *testing.T) {
	facade, service, turns, b, input := sharedTurns(t)
	ctx := context.Background()
	live, err := facade.Create(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	kept := turns.Retain("handle", input.Binding, live, func(context.Context) error { checked++; return nil })
	got, err := turns.Get("handle")
	if err != nil || got != kept || got.Conversation != live || got.Binding != input.Binding || got.ID != "handle" {
		t.Fatal(got, err)
	}
	if next, err := service.Next(ctx, turn.NextCommand{DeadlineMillis: 100}); err != nil || next.Handle != "handle" {
		t.Fatal(next, err)
	}
	if _, err := service.Send(ctx, turn.SendCommand{Handle: "handle", DeadlineMillis: 100}); err != nil || checked != 1 || b.sends != 1 {
		t.Fatal(err, checked, b.sends)
	}
	// A copy of the handle is another one, which a consumer refuses.
	other := *live
	turns.Retain("handle", input.Binding, &other, nil)
	if got, err := turns.Get("handle"); err != nil || got.Conversation == live {
		t.Fatal(got, err)
	}
}

// A turn that the registry's owner admitted has one Handle, which belongs to the
// facade: it can be followed there.
func TestAnAdmittedTurnHasOneHandleOfTheFacade(t *testing.T) {
	facade, service, turns, _, input := sharedTurns(t)
	ctx := context.Background()
	admitted, err := service.Create(ctx, turn.CreateCommand{OperationID: "operation", SessionID: "session", Prompt: input.Prompt, Required: domainselection.RequiredControls{Model: true, Effort: true}, Selection: domainselection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "cheap", Effort: "low"}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := turns.Get(admitted.Handle)
	if err != nil {
		t.Fatal(err)
	}
	second, err := turns.Get(admitted.Handle)
	if err != nil || first != second || first.Binding != conversation.Binding(admitted.Binding) {
		t.Fatal(first, second, err)
	}
	if err := first.Conversation.WithState(ctx, func(s conversation.State) error {
		if s.Binding != first.Binding {
			t.Error("the state of another turn", s)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	next := input
	next.Binding = first.Binding
	next.Binding.TurnID, next.Binding.OperationID = "next", "next"
	next.Binding.TurnGeneration++
	stranger, _, _ := fixture(t)
	// The facade gets as far as the unfinished turn; another one refuses the handle.
	_, own := facade.Follow(ctx, first.Conversation, next)
	_, foreign := stranger.Follow(ctx, first.Conversation, next)
	if own == nil || foreign == nil || own.Error() == foreign.Error() {
		t.Fatal("the handle is not the facade's", own, foreign)
	}
}

func TestAnUnknownOrAbsentTurnIsRefused(t *testing.T) {
	_, _, turns, _, input := sharedTurns(t)
	if got, err := turns.Get("none"); got != (conversation.Turn{}) || err == nil || err.Error() != "chat_handle_refused" {
		t.Fatal(got, err)
	}
	turns.Retain("absent", input.Binding, nil, nil)
	got, err := turns.Get("absent")
	if err != nil || got.Conversation != nil {
		t.Fatal(got, err)
	}
	var failure *conversation.Failure
	if err := got.Conversation.Send(context.Background(), 100); !errors.As(err, &failure) {
		t.Fatal(err)
	}
}

// A turn that was looked up before its ID was retained again sends nothing.
func TestAKeptTurnNeverSendsTheOneThatReplacedIt(t *testing.T) {
	_, _, turns, b, input := sharedTurns(t)
	ctx := context.Background()
	checked := errors.New("the check of the replacement")
	kept := turns.Retain("handle", input.Binding, &conversation.Handle{}, nil)
	replacement := turns.Retain("handle", input.Binding, &conversation.Handle{}, func(context.Context) error { return checked })
	if err := kept.Send(ctx, 100); err == nil || err.Error() != "chat_handle_refused" {
		t.Fatal(err)
	}
	for _, change := range []func(*conversation.Turn){
		func(v *conversation.Turn) { v.ID = "other" },
		func(v *conversation.Turn) { v.Binding.TurnGeneration++ },
		func(v *conversation.Turn) { v.Conversation = kept.Conversation },
	} {
		altered := replacement
		change(&altered)
		if err := altered.Send(ctx, 100); err == nil || err.Error() != "chat_handle_refused" {
			t.Fatal("altered view reached the guard", err)
		}
	}
	current := turns.Retain("handle", input.Binding, replacement.Conversation, func(context.Context) error { return checked })
	if err := replacement.Send(ctx, 100); err == nil || err.Error() != "chat_handle_refused" {
		t.Fatal("a retained pointer revived the old view", err)
	}
	if err := current.Send(ctx, 100); !errors.Is(err, checked) || b.sends != 0 {
		t.Fatal(err, b.sends)
	}
}
