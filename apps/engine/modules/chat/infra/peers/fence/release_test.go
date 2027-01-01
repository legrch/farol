package fence

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (r *recorded) Release(_ context.Context, request fence.ReleaseRequest) (*fence.ReleaseResponse, error) {
	r.said = append(r.said, request)
	return &fence.ReleaseResponse{}, r.err
}

func TestReleaseMapsTheRequestAndKeepsTheError(t *testing.T) {
	ctx := t.Context()
	for _, failed := range []error{nil, errors.New("held")} {
		double := &recorded{err: failed}
		p := &Client{computer: double}
		if err := p.Release(ctx, "task"); !errors.Is(err, failed) || (failed == nil) != (err == nil) {
			t.Fatal(err, failed)
		}

		if !reflect.DeepEqual(double.said, []any{fence.ReleaseRequest{TaskID: "task"}}) {
			t.Fatal(double.said)
		}
	}
}
