package intent

import (
	"context"
	"reflect"
	"testing"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (r *recorded) Approve(_ context.Context, in intentpeer.ApproveRequest) (*intentpeer.ApproveResponse, error) {
	r.said = in
	return &intentpeer.ApproveResponse{}, r.err
}

func TestApproveKeepsTheWholeRequestAndError(t *testing.T) {
	owner := &recorded{}
	p := New(owner, nil, nil)
	same := intentpeer.Receipt(receipt)
	want := intentpeer.ApproveRequest{
		OperationID:           "b",
		Receipt:               same,
		ConfirmedPrincipalKey: "key",
		State:                 "observed",
		Source:                "page",
		PrincipalKey:          "key",
		ObservedAtMillis:      1,
		ExpiresAtMillis:       2,
	}
	if err := p.Approve(ctx, peerport.ApproveParams{
		Operation: "b",
		Receipt:   receipt,
		Principal: "key",
		Seen: approval.AccountObservation{
			State:            "observed",
			Source:           "page",
			PrincipalKey:     "key",
			ObservedAtMillis: 1,
			ExpiresAtMillis:  2,
		},
	}); err != nil || !reflect.DeepEqual(owner.said, want) {
		t.Errorf("%+v %v", owner.said, err)
	}
	owner.err = errLost
	if err := p.Approve(ctx, peerport.ApproveParams{
		Operation: "b",
		Receipt:   receipt,
		Principal: "key",
		Seen: approval.AccountObservation{
			State:            "observed",
			Source:           "page",
			PrincipalKey:     "key",
			ObservedAtMillis: 1,
			ExpiresAtMillis:  2,
		},
	}); err != errLost {
		t.Error(err)
	}
}
