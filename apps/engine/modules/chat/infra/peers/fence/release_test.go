package fence

import (
	"context"
	"errors"
	"reflect"
	"testing"

	fencepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (r *recorded) Release(_ context.Context, request fencepeer.ReleaseRequest) (*fencepeer.ReleaseResponse, error) {
	r.said = append(r.said, request)
	return &fencepeer.ReleaseResponse{}, r.err
}

func TestReleaseMapsTheRequestAndKeepsTheError(t *testing.T) {
	ctx := t.Context()
	for _, failed := range []error{nil, errors.New("held")} {
		double := &recorded{err: failed}
		p := &Client{computer: double}
		if err := p.Release(ctx, "task"); !errors.Is(err, failed) || (failed == nil) != (err == nil) {
			t.Fatal(err, failed)
		}

		if !reflect.DeepEqual(double.said, []any{fencepeer.ReleaseRequest{TaskID: "task"}}) {
			t.Fatal(double.said)
		}
	}
}
