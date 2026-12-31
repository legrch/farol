package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestARetainedTurnIsReachedLikeAnAdmittedOne(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	binding := turn.TurnBinding{TurnID: "outside"}
	outside := scriptedAdmission(binding)
	if err := r.views.Retain("outside", binding, outside, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := r.State(ctx, StateQuery{Handle: "outside"}); err != nil || got.Binding != binding {
		t.Fatal(got, err)
	}
	if err := r.sendPage(ctx, "outside", 0); err != nil || outside.sent != 1 {
		t.Fatal(err, outside.sent)
	}
	r.chats.prepared = &binding
	if handle, _, err := r.next(ctx, 0); err != nil || handle != "outside" {
		t.Fatal(handle, err)
	}
	r.create(t, "operation")
	if r.counts(t) != (retained{Retained: 2, Claimed: 1}) {
		t.Fatal(r.counts(t))
	}
}

func TestAHandleCannotBeReboundToAnotherTurn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	other := first.Binding
	other.TaskEpoch++
	if err := r.views.Retain(first.Handle, other, scriptedAdmission(other), nil); err != ErrHandleRefused {
		t.Fatal(err)
	}
	r.parts.NewID = func() (string, error) { return first.Handle, nil }
	if out, err := r.Create(ctx, CreateCommand{OperationID: "second", SessionID: "session"}); out != nil || err != ErrHandleRefused || len(r.chats.calls) != 1 {
		t.Fatal(out, err)
	}
	if out, err := r.Read(ctx, ReadQuery{Handle: first.Handle}); err != nil || out.Binding != first.Binding {
		t.Fatal(out, err)
	}
}
