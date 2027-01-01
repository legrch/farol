package intent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (r *recorded) Admit(_ context.Context, in intent.AdmitRequest) (*intent.AdmitResponse, error) {
	r.said = in
	return &intent.AdmitResponse{Receipt: intent.Receipt(receipt)}, r.err
}

func TestAdmitKeepsTheWholeRequestAndError(t *testing.T) {
	owner := &recorded{}
	p := New(owner, nil, nil)

	want := intent.AdmitRequest{OperationID: "a", Publication: intent.Publication{Fence: "7"}, SessionID: "s", TaskID: "t", TurnID: "u", WorkspaceID: "w", Digest: "d"}

	call := func() error {
		got, err := p.Admit(ctx, peer.ReadAdmission{OperationID: "a", Publication: read.Publication{Fence: "7"}, SessionID: "s", TaskID: "t", TurnID: "u", Workspace: "w", Digest: "d"})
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
