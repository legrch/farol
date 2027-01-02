package intent

import (
	"context"
	"reflect"
	"testing"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (r *recorded) Withdraw(_ context.Context, in intentpeer.WithdrawRequest) (*intentpeer.WithdrawResponse, error) {
	r.said = in
	return &intentpeer.WithdrawResponse{}, r.err
}

func TestWithdrawKeepsTheWholeRequestAndError(t *testing.T) {
	owner := &recorded{}
	p := New(owner, nil, nil)
	same := intentpeer.Receipt(receipt)
	want := intentpeer.WithdrawRequest{
		OperationID: "e",
		Receipt:     same,
	}
	if err := p.Withdraw(ctx, peerport.WithdrawParams{
		Operation: "e",
		Receipt:   receipt,
	}); err != nil || !reflect.DeepEqual(owner.said, want) {
		t.Errorf("%+v %v", owner.said, err)
	}
	owner.err = errLost
	if err := p.Withdraw(ctx, peerport.WithdrawParams{
		Operation: "e",
		Receipt:   receipt,
	}); err != errLost {
		t.Error(err)
	}
}
