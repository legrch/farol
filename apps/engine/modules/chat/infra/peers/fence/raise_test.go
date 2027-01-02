package fence

import (
	"context"
	"errors"
	"reflect"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	fencepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (r *recorded) Raise(_ context.Context, request fencepeer.RaiseRequest) (*fencepeer.RaiseResponse, error) {
	r.said = append(r.said, request)
	return &fencepeer.RaiseResponse{}, r.err
}

func TestRaiseMapsTheRequestAndKeepsTheError(t *testing.T) {
	ctx := t.Context()
	for _, failed := range []error{nil, errors.New("held")} {
		double := &recorded{err: failed}
		p := &Client{computer: double}
		if err := p.Raise(ctx, clientport.RaiseParams{
			OperationID: "op",
			TaskID:      "task",
		}); !errors.Is(err, failed) || (failed == nil) != (err == nil) {
			t.Fatal(err, failed)
		}
		phase := fencepeer.Phase{
			OperationID: "op",
			TaskID:      "task",
		}
		if !reflect.DeepEqual(double.said, []any{fencepeer.RaiseRequest{Phase: phase}}) {
			t.Fatal(double.said)
		}
	}
}
