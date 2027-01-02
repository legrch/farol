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
	if err := r.Retain(RetainParams{
		Handle:     "outside",
		Binding:    binding,
		Live:       outside,
		BeforeSend: nil,
	}); err != nil {
		t.Fatal(err)
	}
	if stateResult, err := r.State(ctx, "outside"); err != nil || stateResult.Binding != binding {
		t.Fatal(stateResult, err)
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
	if err := r.Retain(RetainParams{
		Handle:     first.Handle,
		Binding:    other,
		Live:       scriptedAdmission(other),
		BeforeSend: nil,
	}); err != capabilityport.ErrHandleRefused {
		t.Fatal(err)
	}
	r.parts.NewID = func() (string, error) { return first.Handle, nil }
	if createResult, err := r.Create(ctx, capabilityport.NewTurn{
		OperationID: "second",
		SessionID:   "session",
	}); createResult != nil || err != capabilityport.ErrHandleRefused || len(r.chats.calls) != 1 {
		t.Fatal(createResult, err)
	}
	if reading, err := r.Read(ctx, first.Handle); err != nil || reading.Binding != first.Binding {
		t.Fatal(reading, err)
	}
}
