package fence

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (r *recorded) Standing(_ context.Context, request fence.StandingRequest) (*fence.StandingResponse, error) {
	r.said = append(r.said, request)
	if r.err != nil {
		return nil, r.err
	}
	return &fence.StandingResponse{Recorded: true}, nil
}

func TestStandingMapsTheRequestAndKeepsTheError(t *testing.T) {
	ctx := t.Context()
	for _, failed := range []error{nil, errors.New("held")} {
		double := &recorded{err: failed}
		p := &Client{computer: double}
		if standing, err := p.Standing(ctx); !errors.Is(err, failed) || standing != (failed == nil) {
			t.Fatal(standing, err)
		}

		if !reflect.DeepEqual(double.said, []any{fence.StandingRequest{}}) {
			t.Fatal(double.said)
		}
	}
}
