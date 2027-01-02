package intent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (r *recorded) Admit(_ context.Context, in intentpeer.AdmitRequest) (*intentpeer.AdmitResponse, error) {
	r.said = in
	return &intentpeer.AdmitResponse{Receipt: intentpeer.Receipt(receipt)}, r.err
}

func TestAdmitKeepsTheWholeRequestAndError(t *testing.T) {
	owner := &recorded{}
	p := New(owner, nil, nil)

	want := intentpeer.AdmitRequest{
		OperationID: "a",
		Publication: intentpeer.Publication{Fence: "7"},
		SessionID:   "s",
		TaskID:      "t",
		TurnID:      "u",
		WorkspaceID: "w",
		Digest:      "d",
	}

	call := func() error {
		got, err := p.Admit(ctx, peerport.ReadAdmission{
			OperationID: "a",
			Publication: read.Publication{Fence: "7"},
			SessionID:   "s",
			TaskID:      "t",
			TurnID:      "u",
			Workspace:   "w",
			Digest:      "d",
		})
		if err == nil && got != receipt {
			return errors.New("crossed receipt")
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
