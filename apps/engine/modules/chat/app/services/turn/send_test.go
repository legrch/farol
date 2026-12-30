package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestTheRetainedCheckRunsBeforeEverySend(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	checks := 0
	var refuse error
	check := func(ctx context.Context) error {
		if _, err := r.Send(ctx, SendCommand{Handle: "live"}); err != capability.ErrBusy {
			t.Fatal("second guard entered", err)
		}
		if checks++; live.sent != checks-1 {
			t.Error("the message went before its check")
		}
		return refuse
	}
	if _, err := r.views.Retain("live", turn.TurnBinding{}, live, check, live); err != nil {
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
	var checks int
	binding := turn.TurnBinding{TurnID: "same"}
	kept, replacement := scriptedAdmission(binding), scriptedAdmission(binding)
	first, err := r.views.Retain("live", binding, kept, nil, kept)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.views.Send(ctx, first, 100); err != nil || kept.sent != 1 {
		t.Fatal(err, kept.sent)
	}
	check := func(context.Context) error { checks++; return nil }
	second, err := r.views.Retain("live", binding, replacement, check, replacement)
	if err != nil {
		t.Fatal(err)
	}
	copy := *second
	for _, stale := range []*View{first, &copy, nil} {
		if err := r.views.Send(ctx, stale, 100); err != ErrHandleRefused || checks != 0 || kept.sent != 1 || replacement.sent != 0 {
			t.Fatal(err, checks, kept.sent, replacement.sent)
		}
	}
	if err := r.views.Send(ctx, second, 100); err != nil || replacement.sent != 1 || checks != 1 {
		t.Fatal(err, replacement.sent, checks)
	}

	// A replacement can win during the guard, even with the same live pointer.
	replace := func(context.Context) error {
		_, err := r.views.Retain("live", binding, replacement, check, replacement)
		return err
	}
	third, err := r.views.Retain("live", binding, replacement, replace, replacement)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.views.Send(ctx, third, 100); err != ErrHandleRefused || replacement.sent != 1 || checks != 1 {
		t.Fatal(err, replacement.sent, checks)
	}
}

func TestSendReturnsTheFailureAsItIs(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	admitted := r.create(t, "operation")
	handle := admitted.Handle
	live.step = func(ctx context.Context, _ string) {
		r.free(t, "send")
		if _, err := r.views.Retain(handle, admitted.Binding, scriptedAdmission(admitted.Binding), nil, nil); err != ErrHandleRefused {
			t.Fatal("released a turn while its send was blocked", err)
		}
		if _, err := r.Send(ctx, SendCommand{Handle: handle}); err != capability.ErrBusy {
			t.Fatal("concurrent send", err)
		}
	}
	for _, want := range []error{client.ErrNotHandedOut, capability.ErrBusy, errStep} {
		live.err = want
		if _, err := r.Send(ctx, SendCommand{Handle: handle}); err != want {
			t.Fatal(want, err)
		}
	}
}
