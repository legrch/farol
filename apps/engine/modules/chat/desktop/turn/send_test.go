package turn

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// wired is one prepared, tool-disabled turn.
func wired(t *testing.T) (*chatFixture, wire.ChatHandle) {
	t.Helper()
	f := newChatFixture(t)
	h, err := f.ingress.create(context.Background(), "wired", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	if handle, full, err := f.ingress.Next(context.Background(), stepDeadline()); err != nil || full || handle != h.HandleId {
		t.Fatal("prepared another handle", handle, full, err)
	}
	return f, *h
}

func TestSendRunsTheRetainedCheckBeforeDisclosure(t *testing.T) {
	f, h := wired(t)
	owned, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("disclosure withdrawn")
	retained := f.ingress.Retain("retained", owned.Binding, owned.Conversation, func(context.Context) error { return refused })
	if err := retained.Send(context.Background(), 10000); err != refused || f.physical.sends != 0 {
		t.Fatal("retained check did not guard Send", err, f.physical.sends)
	}
}

// The sender of queued turns takes its two steps by the turn's own name.
func TestTheSendersStepsNameTheTurn(t *testing.T) {
	ctx := context.Background()
	deadline := uint64(time.Now().Add(10 * time.Second).UnixMilli())
	f := newChatFixture(t)
	h, err := f.ingress.create(ctx, "sender", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	if handle, full, err := f.ingress.Next(ctx, deadline); err != nil || full || handle != h.HandleId {
		t.Fatal(handle, full, err)
	}
	if err := f.ingress.Send(ctx, "absent", deadline); err != turnsvc.ErrHandleRefused {
		t.Fatal(err)
	}
	if err := f.ingress.Send(ctx, h.HandleId, deadline); err != nil || f.physical.sends != 1 {
		t.Fatal(err, f.physical.sends)
	}
	// Nothing is queued any more, which is no full house.
	if handle, full, err := f.ingress.Next(ctx, deadline); err == nil || full || handle != "" {
		t.Fatal(handle, full, err)
	}
}

func TestAnUnsentStepNamesItsTurnAndIsNotUnknown(t *testing.T) {
	f := newChatFixture(t)
	h, err := f.ingress.create(context.Background(), "unsent", chatInput(false))
	if err != nil {
		t.Fatal(err)
	}
	f.physical.unsent = true
	if handle, full, err := f.ingress.Next(context.Background(), stepDeadline()); handle != h.HandleId || full || !errors.Is(err, client.ErrNotHandedOut) {
		t.Fatal(handle, full, err)
	}
	f, sent := wired(t)
	f.physical.unsent = true
	if err := f.ingress.Send(context.Background(), sent.HandleId, stepDeadline()); !errors.Is(err, client.ErrNotHandedOut) || f.physical.sends != 0 {
		t.Fatal(err)
	}
}
