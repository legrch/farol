package intent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (r *recorded) Promote(_ context.Context, in intentpeer.PromoteRequest) (*intentpeer.PromoteResponse, error) {
	r.said = in
	return &intentpeer.PromoteResponse{
		HandleID: "handle",
		Binding: intentpeer.Binding{
			TaskID:    "t",
			TaskEpoch: 1,
		},
	}, r.err
}

// Only the refusal of a writer at work leaves the preview to be sent later.
func TestOnlyABusyChatIsBusy(t *testing.T) {
	for _, row := range []struct {
		err  error
		busy bool
	}{
		{failure.New(failure.Refused, busyCode), true},
		{failure.New(failure.Unknown, busyCode), false},
		{failure.New(failure.Refused, "read_intent_withdrawn"), false},
		{errors.New(busyCode), false},
	} {
		if _, busy, err := New(&recorded{err: row.err}, nil, nil).Promote(ctx, "d", receipt, capture, "prompt"); busy != row.busy || err != row.err {
			t.Error(row.err, busy, err)
		}
	}
}

func TestPromoteKeepsTheWholeRequestAndError(t *testing.T) {
	owner := &recorded{}
	p := New(owner, nil, nil)
	same := intentpeer.Receipt(receipt)
	want := intentpeer.PromoteRequest{
		OperationID: "d",
		Receipt:     same,
		Capture:     given(capture),
		Prompt:      "prompt",
	}

	call := func() error {
		got, busy, err := p.Promote(ctx, "d", receipt, capture, "prompt")
		if err == nil && (busy || got != read.Turn{
			HandleID: "handle",
			Binding: turn.TurnBinding{
				TaskID:    "t",
				TaskEpoch: 1,
			},
		}) {
			return errors.New("crossed turn")
		}
		return err
	}
	if err := call(); err != nil || !reflect.DeepEqual(owner.said, want) {
		t.Errorf("%+v %v", owner.said, err)
	}
	owner.err = errLost
	if err := call(); err != errLost {
		t.Error(err)
	}
}
