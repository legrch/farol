package publication

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// An amendment replaces what one publication carries for another owner. The
// fence, the approval and the receipt stay, and a publication that was
// withdrawn or is another one is left alone.
func TestAmendReplacesOnlyTheCarriedSelection(t *testing.T) {
	h, prepare := publishable(t)
	out, err := (Publisher{Root: h.svc, Prepare: prepare}).Publish(context.Background(), PublishCommand{OperationID: "op"})
	if err != nil {
		t.Fatal(err)
	}
	before := h.svc.known.Clone()
	selected := func(context.Context, authority.Approval) (any, error) {
		if mutexHeld(&h.state) || mutexHeld(&h.fence) {
			t.Fatal("selection ran under a root gate")
		}
		return &selection{name: "amended"}, nil
	}
	amend := func(publication wire.Publication, sel func(context.Context, authority.Approval) (any, error)) (bool, error) {
		got, err := (Amendment{Root: h.svc, Select: sel}).Amend(context.Background(), AmendCommand{Publication: publication})
		if err != nil {
			return false, err
		}
		return got.Amended, nil
	}
	other := out.Publication
	other.PublishOperationID = "another"
	if amended, err := amend(other, selected); amended || err != nil || h.svc.known.Task.(*selection).name != "task" {
		t.Fatal("another publication", amended, err)
	}
	failed := errors.New("no route")
	if amended, err := amend(out.Publication, func(context.Context, authority.Approval) (any, error) { return nil, failed }); amended || !errors.Is(err, failed) {
		t.Fatal("a failed selection", amended, err)
	}
	if amended, err := amend(out.Publication, selected); !amended || err != nil {
		t.Fatal(amended, err)
	}
	known := h.svc.known
	if known.Task.(*selection).name != "amended" || before.Task.(*selection).name != "task" || known.Publication != out.Publication ||
		!reflect.DeepEqual(known.Approval, before.Approval) || h.svc.activation.Revision != 1 || len(h.updates) != 1 || len(h.claimed) != 1 {
		t.Fatalf("record %+v", known)
	}
	// A withdrawal that comes while the selection is made wins.
	amended, err := amend(out.Publication, func(context.Context, authority.Approval) (any, error) {
		if _, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil {
			t.Fatal(err)
		}
		return &selection{name: "late"}, nil
	})
	if amended || err != nil || h.svc.known.Task.(*selection).name != "amended" {
		t.Fatal("a withdrawn publication", amended, err)
	}
}
