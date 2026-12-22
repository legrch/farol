package turn

import (
	"context"
	"fmt"
	"testing"
)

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
	handles, entries, effects := len(f.ingress.handles), len(f.journal.entries), f.effects()
	for _, id := range []string{"lost-reply-start", "later-0", "later-1499"} {
		if out, err := f.ingress.start(ctx, id, chatStartInput()); err == nil || out != nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("reused operation ID admitted", id, out, err)
		}
		if out, err := f.ingress.create(ctx, id, chatStartFollowInput(started, started.Handle)); err == nil || out != nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("reused operation ID admitted by create", id, out, err)
		}
	}
	if len(f.ingress.handles) != handles || len(f.journal.entries) != entries || f.effects() != effects {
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
