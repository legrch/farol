package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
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
