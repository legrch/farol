package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

func TestTheRetainedCheckRunsBeforeEverySend(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	checks := 0
	var refuse error
	check := func(context.Context) error {
		if checks++; live.sent != checks-1 {
			t.Error("the message went before its check")
		}
		return refuse
	}
	if _, err := r.Retain(ctx, RetainCommand{Handle: "live", Live: live, BeforeSend: check}); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 2; n++ {
		if _, err := r.Send(ctx, SendCommand{Handle: "live"}); err != nil || checks != n || live.sent != n {
			t.Fatal(err, checks, live.sent)
		}
	}
	refuse = errStep
	if out, err := r.Send(ctx, SendCommand{Handle: "live"}); out != nil || err != errStep || checks != 3 || live.sent != 2 {
		t.Fatal(out, err, checks, live.sent)
	}
}

// A caller that kept a turn sends that one, and nothing once another conversation
// was retained under its handle.
func TestAKeptTurnNeverSendsItsReplacement(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	kept, replacement := &scriptedLive{}, &scriptedLive{}
	retain := func(live *scriptedLive) {
		check := func(context.Context) error {
			if live == replacement && replacement.sent == 0 {
				t.Error("the check of the replacement ran for the kept turn")
			}
			return nil
		}
		if _, err := r.Retain(ctx, RetainCommand{Handle: "live", Live: live, View: live, BeforeSend: check}); err != nil {
			t.Fatal(err)
		}
	}
	retain(kept)
	if _, err := r.Send(ctx, SendCommand{Handle: "live", View: kept}); err != nil || kept.sent != 1 {
		t.Fatal(err, kept.sent)
	}
	retain(replacement)
	if out, err := r.Send(ctx, SendCommand{Handle: "live", View: kept}); out != nil || err != ErrHandleRefused || kept.sent != 1 || replacement.sent != 0 {
		t.Fatal(out, err, kept.sent, replacement.sent)
	}
	replacement.sent = 1
	if _, err := r.Send(ctx, SendCommand{Handle: "live", View: replacement}); err != nil || replacement.sent != 2 {
		t.Fatal(err, replacement.sent)
	}
}

func TestSendReturnsTheFailureAsItIs(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	for _, want := range []error{client.ErrNotHandedOut, capability.ErrBusy, errStep} {
		live.err = want
		if _, err := r.Send(ctx, SendCommand{Handle: handle}); err != want {
			t.Fatal(want, err)
		}
	}
}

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
