package turn

import (
	"context"
	"errors"
	"fmt"
	"testing"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

func TestAKeptHandleNeverSendsTheTurnThatReplacedIt(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	id := f.startOrdinary(t, "kept").Handle.HandleId
	kept, err := f.ingress.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	checked := errors.New("the check of the replacement")
	replacement := f.ingress.Retain(id, kept.Binding, &conversation.Handle{}, func(context.Context) error { return checked })
	if err := kept.Send(ctx, 0); !errors.Is(err, turnsvc.ErrHandleRefused) {
		t.Fatal(err)
	}
	if err := replacement.Send(ctx, 0); !errors.Is(err, checked) {
		t.Fatal(err)
	}
}

// A used ID is refused for the whole lifetime: a successful start whose reply
// was lost cannot be admitted again, however many operations came after it.
func TestChatStartReusedOperationStaysRefusedAfterLifetimeBudgetWouldHaveBeenSpent(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "lost-reply-start")
	invalid := chatStartInput()
	invalid.Profiles[0].Executor = "unsupported"
	for n := range 1500 {
		if _, err := f.ingress.start(ctx, fmt.Sprintf("later-%d", n), invalid); err == nil {
			t.Fatal("invalid model admitted")
		}
	}
	handles, entries, effects := f.retained(), len(f.journal.entries), f.effects()
	for _, id := range []string{"lost-reply-start", "later-0", "later-1499"} {
		if out, err := f.ingress.start(ctx, id, chatStartInput()); err == nil || out != nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("reused operation ID admitted", id, out, err)
		}
		if out, err := f.ingress.create(ctx, id, chatStartFollowInput(started, started.Handle)); err == nil || out != nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("reused operation ID admitted by create", id, out, err)
		}
	}
	if f.retained() != handles || len(f.journal.entries) != entries || f.effects() != effects {
		t.Fatal("refused reuse minted work", f.effects())
	}
}

func TestChatRefusedCreateKeepsItsOperationClaimed(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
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
