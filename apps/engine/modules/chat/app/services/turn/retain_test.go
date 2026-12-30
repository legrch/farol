package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestARetainedTurnIsReachedLikeAnAdmittedOne(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	view := new(int)
	binding := turn.TurnBinding{TurnID: "outside"}
	outside := scriptedAdmission(binding)
	if _, err := r.views.Retain("outside", binding, outside, nil, view); err != nil {
		t.Fatal(err)
	}
	got, err := r.views.Get("outside", func(capability.LiveConversation) any { t.Error("another view"); return nil })
	if err != nil || got.Binding != binding || got.Conversation != view {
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
	if out, err := r.views.Retain(first.Handle, other, scriptedAdmission(other), nil, nil); out != nil || err != ErrHandleRefused {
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
