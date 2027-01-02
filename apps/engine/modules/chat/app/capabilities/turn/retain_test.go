package turn

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestARetainedTurnIsReachedLikeAnAdmittedOne(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	binding := turn.TurnBinding{TurnID: "outside"}
	outside := scriptedAdmission(binding)
	if err := r.Retain("outside", binding, outside, nil); err != nil {
		t.Fatal(err)
	}
	if got, _, err := r.State(ctx, "outside"); err != nil || got != binding {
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
	if r.retained(t) != 2 || !r.spent(t, "operation") || r.spent(t, "outside") {
		t.Fatal(r.retained(t))
	}
}

func TestAHandleCannotBeReboundToAnotherTurn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	other := first.Binding
	other.TaskEpoch++
	if err := r.Retain(first.Handle, other, scriptedAdmission(other), nil); err != capabilityport.ErrHandleRefused {
		t.Fatal(err)
	}
	r.parts.NewID = func() (string, error) { return first.Handle, nil }
	if out, _, err := r.Create(ctx, capabilityport.NewTurn{
		OperationID: "second",
		SessionID:   "session",
	}); out != "" || err != capabilityport.ErrHandleRefused || len(r.chats.calls) != 1 {
		t.Fatal(out, err)
	}
	if out, _, err := r.Read(ctx, first.Handle); err != nil || out != first.Binding {
		t.Fatal(out, err)
	}
}
