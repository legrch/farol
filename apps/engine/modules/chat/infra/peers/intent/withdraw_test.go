package intent

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (r *recorded) Withdraw(_ context.Context, in intent.WithdrawRequest) (*intent.WithdrawResponse, error) {
	r.said = in
	return &intent.WithdrawResponse{}, r.err
}

func TestWithdrawKeepsTheWholeRequestAndError(t *testing.T) {
	owner := &recorded{}
	p := New(owner, nil, nil)
	same := intent.Receipt(receipt)
	want := intent.WithdrawRequest{OperationID: "e", Receipt: same}
	if err := p.Withdraw(ctx, "e", receipt); err != nil || !reflect.DeepEqual(owner.said, want) {
		t.Errorf("%+v %v", owner.said, err)
	}
	owner.err = errLost
	if err := p.Withdraw(ctx, "e", receipt); err != errLost {
		t.Error(err)
	}
}
