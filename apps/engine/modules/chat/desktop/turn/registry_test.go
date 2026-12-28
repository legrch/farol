package turn

import (
	"context"
	"errors"
	"testing"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

// A handle that was looked up before its ID was retained again sends nothing.
func TestAKeptHandleNeverSendsTheTurnThatReplacedIt(t *testing.T) {
	ctx := context.Background()
	f := newChatFixture(t)
	h, err := f.ingress.create(ctx, "kept", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	kept, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	checked := errors.New("the check of the replacement")
	replacement := f.ingress.Retain(h.HandleId, kept.Binding, &conversation.Handle{}, func(context.Context) error { return checked })
	if err := kept.Send(ctx, 0); !errors.Is(err, turnsvc.ErrHandleRefused) {
		t.Fatal(err)
	}
	if err := replacement.Send(ctx, 0); !errors.Is(err, checked) {
		t.Fatal(err)
	}
}

func TestChatRefusedCreateKeepsItsOperationClaimed(t *testing.T) {
	ctx := context.Background()
	f := newChatFixture(t)
	missing := "missing-previous"
	in := chatInput(false)
	in.PreviousHandle = &missing
	if _, err := f.ingress.create(ctx, "refused-once", in); err == nil || err.Error() != "chat_previous_handle_refused" {
		t.Fatal(err)
	}
	if out, err := f.ingress.create(ctx, "refused-once", chatInput(false)); out != nil || err == nil || err.Error() != "chat_ingress_refused" {
		t.Fatal("refused operation ID was released", out, err)
	}
	if len(f.journal.entries) != 0 {
		t.Fatal("refused create published")
	}
}

// A turn that was admitted outside the owner is reached and sent like any other.
func TestARetainedTurnIsReachedByItsName(t *testing.T) {
	f := newChatFixture(t)
	h, err := f.ingress.create(context.Background(), "reached", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	owned, err := f.ingress.Get(h.HandleId)
	if err != nil || owned.Wire() != *h {
		t.Fatal(owned, err)
	}
	retained := f.ingress.Retain("retained", owned.Binding, owned.Conversation, nil)
	if got, err := f.ingress.Get("retained"); err != nil || got.Wire() != retained.Wire() || f.retained() != 2 {
		t.Fatal(got, err)
	}
	if _, err := f.ingress.Get("absent"); err == nil {
		t.Fatal("an unknown handle was found")
	}
}
