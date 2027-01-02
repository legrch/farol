package intent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (r *recorded) Resolve(_ context.Context, in intentpeer.ResolveRequest) (*intentpeer.ResolveResponse, error) {
	out, err := in.Select("key")
	if err != nil {
		return nil, err
	}
	in.Select = nil
	r.said = in
	return &intentpeer.ResolveResponse{Capture: *out}, r.err
}

func TestAModelThatWasNotChosenIsNoCapture(t *testing.T) {
	_, err := New(&recorded{}, nil, nil).Resolve(ctx, peerport.ResolveParams{
		Operation: "c",
		Receipt:   receipt,
		Digest:    [32]byte{},
	}, func(string) (selection.Capture, error) { return selection.Capture{}, errLost })
	if err != errLost {
		t.Fatal(err)
	}
}

func TestResolveKeepsTheWholeRequestAndError(t *testing.T) {
	owner := &recorded{}
	p := New(owner, nil, nil)
	same := intentpeer.Receipt(receipt)
	want := intentpeer.ResolveRequest{
		OperationID: "c",
		Receipt:     same,
		Digest:      [32]byte{1},
	}
	choose := func(account string) (selection.Capture, error) {
		if account != "key" {
			return selection.Capture{}, errLost
		}
		return capture, nil
	}

	call := func() error {
		got, err := p.Resolve(ctx, peerport.ResolveParams{
			Operation: "c",
			Receipt:   receipt,
			Digest:    [32]byte{1},
		}, choose)
		if err == nil && got != capture {
			return errors.New("crossed capture")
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
