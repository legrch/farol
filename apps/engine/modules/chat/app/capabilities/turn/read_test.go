package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func TestReadsAnswerForTheirTurn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	r.chats.live = &scriptedLive{name: "second"}
	r.create(t, "second")
	binding, result, err := r.Read(ctx, first.Handle)
	if err != nil || binding != first.Binding || result.ResultID != "first" {
		t.Fatal(binding, result, err)
	}
	binding, state, err := r.State(ctx, first.Handle)
	if err != nil || binding != first.Binding || state.ProviderConversationID != "first" {
		t.Fatal(binding, state, err)
	}
	events, err := r.ReadEvents(ctx, first.Handle, 7)
	if err != nil || len(events) != 1 || events[0].Sequence != 8 {
		t.Fatal(events, err)
	}
}

func TestAFailedReadReturnsItsErrorAsItIs(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	for _, want := range []error{capability.ErrBusy, errStep} {
		live.err = want
		if _, _, err := r.Read(ctx, handle); err != want {
			t.Fatal(err)
		}
		if _, _, err := r.State(ctx, handle); err != want {
			t.Fatal(err)
		}
		if out, err := r.ReadEvents(ctx, handle, 0); out != nil || err != want {
			t.Fatal(out, err)
		}
	}
}

func TestAnEarlierAnswerCannotBeReadOrAcknowledgedAsTheNext(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	later := &scriptedLive{name: "later"}
	r.chats.live = later
	handle, _, err := r.Create(ctx, capability.NewTurn{OperationID: "later", SessionID: "session", Previous: &first.Handle})
	if err != nil {
		t.Fatal(err)
	}
	later.state.Binding = first.Binding
	if _, _, err := r.Read(ctx, handle); err != domain.ErrTurnCorrelation {
		t.Fatal(err)
	}
	if err := r.Acknowledge(ctx, handle, "first"); err != domain.ErrTurnCorrelation {
		t.Fatal(err)
	}
	if _, out, err := r.Read(ctx, first.Handle); err != nil || out.ResultID != "first" {
		t.Fatal(out, err)
	}
}
