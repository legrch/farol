package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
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
	events, err := r.Events(ctx, EventsQuery{Handle: first.Handle, After: 7})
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
		if out, err := r.Events(ctx, EventsQuery{Handle: handle}); out != nil || err != want {
			t.Fatal(out, err)
		}
	}
}
