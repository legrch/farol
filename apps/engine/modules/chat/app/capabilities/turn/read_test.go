package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func TestReadsAnswerForTheirTurn(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	r.chats.live = &scriptedLive{name: "second"}
	r.create(t, "second")
	reading, err := r.Read(ctx, first.Handle)
	if err != nil {
		t.Fatal(err)
	}
	binding, result := reading.Binding, reading.Result
	if binding != first.Binding || result.ResultID != "first" {
		t.Fatal(binding, result, err)
	}
}

func TestAFailedReadReturnsItsErrorAsItIs(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	live := &scriptedLive{}
	r.chats.live = live
	handle := r.create(t, "operation").Handle
	for _, want := range []error{capabilityport.ErrBusy, errStep} {
		live.err = want
		if _, err := r.Read(ctx, handle); err != want {
			t.Fatal(err)
		}
	}
}

func TestAnEarlierAnswerCannotBeReadOrAcknowledgedAsTheNext(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.create(t, "first")
	later := &scriptedLive{name: "later"}
	r.chats.live = later
	createResult, err := r.Create(ctx, capabilityport.NewTurn{
		OperationID: "later",
		SessionID:   "session",
		Previous:    &first.Handle,
	})
	if err != nil {
		t.Fatal(err)
	}
	handle := createResult.Handle
	later.state.Binding = first.Binding
	if _, err := r.Read(ctx, handle); err != domain.ErrTurnCorrelation {
		t.Fatal(err)
	}
	if err := r.Acknowledge(ctx, capabilityport.AcknowledgeParams{
		Handle:   handle,
		ResultID: "first",
	}); err != domain.ErrTurnCorrelation {
		t.Fatal(err)
	}
	if reading, err := r.Read(ctx, first.Handle); err != nil || reading.Result.ResultID != "first" {
		t.Fatal(reading, err)
	}
}
