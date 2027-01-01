package fence

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (r *recorded) Lower(_ context.Context, request fence.LowerRequest) (*fence.LowerResponse, error) {
	r.said = append(r.said, request)
	return &fence.LowerResponse{}, r.err
}

func TestLowerMapsTheRequestAndKeepsTheError(t *testing.T) {
	ctx := t.Context()
	for _, failed := range []error{nil, errors.New("held")} {
		double := &recorded{err: failed}
		p := &Client{computer: double}
		if err := p.Lower(ctx, "op"); !errors.Is(err, failed) || (failed == nil) != (err == nil) {
			t.Fatal(err, failed)
		}

		if !reflect.DeepEqual(double.said, []any{fence.LowerRequest{OperationID: "op"}}) {
			t.Fatal(double.said)
		}
	}
}
