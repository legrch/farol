package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// The sender of queued turns takes its two steps by the turn's own name.
func TestTheSendersStepsNameTheTurn(t *testing.T) {
	r := newRegistry(t)
	ctx := context.Background()
	admitted := r.create(t, "one")
	r.chats.prepared = &admitted.Binding
	steps := Dispatched{Turns: r.Service}
	if handle, full, err := steps.Next(ctx, 10); err != nil || full || handle != admitted.Handle {
		t.Fatal(handle, full, err)
	}
	live := r.chats.live.(*scriptedLive)
	if err := steps.Send(ctx, "absent", 10); !errors.Is(err, ErrHandleRefused) || live.sent != 0 {
		t.Fatal(err, live.sent)
	}
	if err := steps.Send(ctx, admitted.Handle, 10); err != nil || live.sent != 1 {
		t.Fatal(err, live.sent)
	}
	live.err = capability.ErrBusy
	if err := steps.Send(ctx, admitted.Handle, 10); err != client.ErrHeldOff {
		t.Fatal(err)
	}
	live.err = nil
	r.chats.prepareErr = client.ErrNotHandedOut
	if handle, full, err := steps.Next(ctx, 10); handle != admitted.Handle || full || !errors.Is(err, client.ErrNotHandedOut) {
		t.Fatal("an unsent step did not name its turn", handle, full, err)
	}
	r.chats.prepareErr = capability.ErrFull
	if handle, full, err := steps.Next(ctx, 10); handle != "" || !full || err != nil {
		t.Fatal("full", handle, full, err)
	}
	r.chats.prepareErr = errors.New("unknown preparation")
	if handle, full, err := steps.Next(ctx, 10); handle != "" || full || err == nil {
		t.Fatal("unknown", handle, full, err)
	}
}

// Work in flight is no failure of the question, and the page is asked for nothing.
func TestTheSendersStepsReadWhereTheTurnStands(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	handle := r.create(t, "one").Handle
	steps := Dispatched{Turns: r.Service}
	for _, row := range []struct {
		state domainconversation.State
		want  client.TurnStanding
	}{
		{domainconversation.State{Phase: "running"}, client.TurnStanding{}},
		{domainconversation.State{Phase: "result-ready", HasResult: true}, client.TurnStanding{Ended: true}},
		{domainconversation.State{Phase: "cancelled", HasResult: true, Unsent: true}, client.TurnStanding{Ended: true, Unsent: true}},
		{domainconversation.State{Phase: "delivered", HasResult: true, Released: true}, client.TurnStanding{Ended: true, Released: true}},
		{domainconversation.State{Phase: "unknown", HasResult: true}, client.TurnStanding{Ended: true, Unknown: true}},
	} {
		live.state = row.state
		if got, err := steps.Stand(ctx, handle); err != nil || got != row.want {
			t.Fatal(got, err)
		}
	}
	live.err = capability.ErrBusy
	if got, err := steps.Stand(ctx, handle); err != nil || got != (client.TurnStanding{Busy: true}) {
		t.Fatal(got, err)
	}
	live.err = errStep
	if got, err := steps.Stand(ctx, handle); err != errStep || got != (client.TurnStanding{}) {
		t.Fatal(got, err)
	}
	if _, err := steps.Stand(ctx, "absent"); err != ErrHandleRefused {
		t.Fatal(err)
	}
}

func TestTheSendersLookNamesTheTurnAndPassesItsFailureOn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	looks := 0
	live := &scriptedLive{step: func(_ context.Context, call string) {
		if call == "observe" {
			looks++
		}
	}}
	r.chats.live = live
	handle := r.create(t, "one").Handle
	steps := Dispatched{Turns: r.Service}
	if err := steps.Observe(ctx, "absent", 10); err != ErrHandleRefused || looks != 0 {
		t.Fatal(err, looks)
	}
	if err := steps.Observe(ctx, handle, 10); err != nil || looks != 1 {
		t.Fatal(err, looks)
	}
	live.err = errStep
	if err := steps.Observe(ctx, handle, 10); err != errStep {
		t.Fatal(err)
	}
}
