package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestNextNamesTheTurnOfThePage(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	r.create(t, "first")
	second := r.create(t, "second")
	r.chats.prepared = &second.Binding
	if out, err := r.Next(ctx, NextCommand{}); err != nil || out.Full || out.Handle != second.Handle {
		t.Fatal(out, err)
	}
	// The turn that no browser was given has ended, and is named beside the error.
	r.chats.prepareErr = client.ErrNotHandedOut
	if out, err := r.Next(ctx, NextCommand{}); !errors.Is(err, client.ErrNotHandedOut) || out == nil || out.Handle != second.Handle {
		t.Fatal(out, err)
	}
}

func TestNextWithoutATurnIsFullOrUnknown(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	for _, waits := range []error{capability.ErrFull, capability.ErrBusy} {
		r.chats.prepareErr = waits
		if out, err := r.Next(ctx, NextCommand{}); err != nil || !out.Full || out.Handle != "" {
			t.Fatal(waits, out, err)
		}
	}
	r.chats.prepareErr = errStep
	if out, err := r.Next(ctx, NextCommand{}); out != nil || err != errStep {
		t.Fatal(out, err)
	}
	r.chats.prepareErr = nil
	for _, prepared := range []*turn.TurnBinding{nil, {TurnID: "nobody's"}} {
		r.chats.prepared = prepared
		if out, err := r.Next(ctx, NextCommand{}); out != nil || err != errPreparedOwnerUnknown {
			t.Fatal(out, err)
		}
	}
}
