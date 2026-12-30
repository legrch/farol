package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestARetainedTurnIsReachedLikeAnAdmittedOne(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	outside := &scriptedLive{name: "outside"}
	view := new(int)
	binding := turn.TurnBinding{TurnID: "outside"}
	if _, err := r.Retain(ctx, RetainCommand{Handle: "outside", Binding: binding, Live: outside, View: view}); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(ctx, GetQuery{Handle: "outside", View: func(capability.LiveConversation) any { t.Error("another view"); return nil }})
	if err != nil || got.Binding != binding || got.View != any(view) {
		t.Fatal(got, err)
	}
	if _, err := r.Send(ctx, SendCommand{Handle: "outside"}); err != nil || outside.sent != 1 {
		t.Fatal(err, outside.sent)
	}
	r.chats.prepared = &binding
	if next, err := r.Next(ctx, NextCommand{}); err != nil || next.Handle != "outside" {
		t.Fatal(next, err)
	}
	r.create(t, "operation")
	if r.counts(t) != (CountResult{Retained: 2, Claimed: 1}) {
		t.Fatal(r.counts(t))
	}
}

func TestAHandleCannotBeReboundToAnotherTurn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	other := first.Binding
	other.TaskEpoch++
	if out, err := r.Retain(ctx, RetainCommand{Handle: first.Handle, Binding: other, Live: &scriptedLive{}}); out != nil || err != ErrHandleRefused {
		t.Fatal(out, err)
	}
	r.parts.NewID = func() (string, error) { return first.Handle, nil }
	if out, err := r.Create(ctx, CreateCommand{OperationID: "second", SessionID: "session"}); out != nil || err != ErrHandleRefused || len(r.chats.calls) != 1 {
		t.Fatal(out, err)
	}
	if out, err := r.Read(ctx, ReadQuery{Handle: first.Handle}); err != nil || out.Binding != first.Binding {
		t.Fatal(out, err)
	}
}
