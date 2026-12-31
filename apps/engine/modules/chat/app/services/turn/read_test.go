package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestReadsAnswerForTheirTurn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	r.chats.live = &scriptedLive{name: "second"}
	r.create(t, "second")
	result, err := r.Read(ctx, ReadQuery{Handle: first.Handle})
	if err != nil || result.Binding != first.Binding || result.Result.ResultID != "first" {
		t.Fatal(result, err)
	}
	state, err := r.State(ctx, StateQuery{Handle: first.Handle})
	if err != nil || state.Binding != first.Binding || state.State.ProviderConversationID != "first" {
		t.Fatal(state, err)
	}
	events, err := r.ReadEvents(ctx, ReadEventsQuery{Handle: first.Handle, After: 7})
	if err != nil || len(events.Frames) != 1 || events.Frames[0].Sequence != 8 {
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
		if out, err := r.Read(ctx, ReadQuery{Handle: handle}); out != nil || err != want {
			t.Fatal(out, err)
		}
		if out, err := r.State(ctx, StateQuery{Handle: handle}); out != nil || err != want {
			t.Fatal(out, err)
		}
		if out, err := r.ReadEvents(ctx, ReadEventsQuery{Handle: handle}); out != nil || err != want {
			t.Fatal(out, err)
		}
	}
}

func TestAnEarlierAnswerCannotBeReadOrAcknowledgedAsTheNext(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	later := &scriptedLive{name: "later"}
	r.chats.live = later
	next, err := r.Create(ctx, CreateCommand{OperationID: "later", SessionID: "session", Previous: &first.Handle})
	if err != nil {
		t.Fatal(err)
	}
	later.state.Binding = first.Binding
	if out, err := r.Read(ctx, ReadQuery{Handle: next.Handle}); out != nil || err != turn.Correlation {
		t.Fatal(out, err)
	}
	if out, err := r.Acknowledge(ctx, AcknowledgeCommand{Handle: next.Handle, ResultID: "first"}); out != nil || err != turn.Correlation {
		t.Fatal(out, err)
	}
	if out, err := r.Read(ctx, ReadQuery{Handle: first.Handle}); err != nil || out.Result.ResultID != "first" {
		t.Fatal(out, err)
	}
}
