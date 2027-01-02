package turn

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func TestEventsAnswerForTheirTurn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	r.chats.live = &scriptedLive{name: "second"}
	r.create(t, "second")
	events, err := r.ReadEvents(ctx, capabilityport.ReadEventsParams{
		Handle: first.Handle,
		After:  7,
	})
	if err != nil || len(events) != 1 || events[0].Sequence != 8 {
		t.Fatal(events, err)
	}
}

func TestAFailedEventReadReturnsItsErrorAsItIs(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	for _, want := range []error{capabilityport.ErrBusy, errStep} {
		live.err = want
		if out, err := r.ReadEvents(ctx, capabilityport.ReadEventsParams{
			Handle: handle,
			After:  0,
		}); out != nil || err != want {
			t.Fatal(out, err)
		}
	}
}
