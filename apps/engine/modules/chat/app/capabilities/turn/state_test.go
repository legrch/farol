package turn

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func TestStateAnswersForItsTurn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	r.chats.live = &scriptedLive{name: "second"}
	r.create(t, "second")
	stateResult, err := r.State(ctx, first.Handle)
	if err != nil {
		t.Fatal(err)
	}
	binding, state := stateResult.Binding, stateResult.State
	if binding != first.Binding || state.ProviderConversationID != "first" {
		t.Fatal(binding, state, err)
	}
}

func TestAFailedStateReturnsItsErrorAsItIs(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	for _, want := range []error{capabilityport.ErrBusy, errStep} {
		live.err = want
		if _, err := r.State(ctx, handle); err != want {
			t.Fatal(err)
		}
	}
}
