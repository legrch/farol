package turn

import (
	"context"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestChatStateSeparatesResultDeliveryAndRelease(t *testing.T) {
	f := newChatFixture(t)
	owned := f.start(t, "state-lifecycle", chatInput(true))
	ctx := context.Background()
	observe := func() {
		t.Helper()
		if err := owned.Conversation.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	// The controlled browser reports the final delta, completion and quiescence
	// separately. Reading state must never advance it or acknowledge delivery.
	observe()
	observe()
	result, err := owned.Conversation.Result(ctx)
	if err != nil || result == nil || !result.Complete || result.Acknowledged {
		t.Fatal("expected a completed result awaiting delivery", err)
	}
	want := wire.ChatState{
		Handle: owned.Wire(), ConversationId: result.ConversationID,
		Phase: "result-ready", HasResult: true,
	}
	check := func() {
		t.Helper()
		writes, prepares := len(f.journal.entries), f.physical.prepares
		sends, observations := f.physical.sends, f.physical.observes
		for range 2 {
			if got := readChatStateFixture(t, f.ingress, want.Handle); got != want {
				t.Fatalf("state = %+v, want %+v", got, want)
			}
		}
		if len(f.journal.entries) != writes || f.physical.prepares != prepares ||
			f.physical.sends != sends || f.physical.observes != observations {
			t.Fatal("reading state wrote to the journal or advanced the browser")
		}
	}
	check()
	if err := owned.Conversation.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	want.Phase, want.DeliveryAcknowledged = "delivered", true
	check()
	observe()
	want.LifecycleSettled, want.Released, want.FollowReady = true, true, true
	check()
}
