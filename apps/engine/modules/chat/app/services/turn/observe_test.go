package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

func TestAnObservationThatReadNothingIsNoFailure(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	for given, want := range map[error]error{nil: nil, capability.ErrBusy: nil, client.ErrNotHandedOut: nil, errStep: errStep} {
		live.err = given
		if _, err := r.Observe(ctx, ObserveCommand{Handle: handle}); err != want {
			t.Fatal(given, err)
		}
	}
}

// What was read of a page is written, whatever became of the caller.
func TestAnObservationOutlivesItsCaller(t *testing.T) {
	r := newRegistry(t)
	ctx, leave := context.WithCancel(context.Background())
	r.chats.live = &scriptedLive{step: func(ctx context.Context, _ string) {
		leave()
		if ctx.Err() != nil {
			t.Error("the caller cut the observation")
		}
	}}
	if _, err := r.Observe(ctx, ObserveCommand{Handle: r.create(t, "operation").Handle}); err != nil || ctx.Err() == nil {
		t.Fatal(err)
	}
}
