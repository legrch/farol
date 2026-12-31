package fence

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

// recorded is a labelled double of Computer's fence contract.
type recorded struct {
	said []any
	err  error
}

func (r *recorded) Raise(_ context.Context, request fence.RaiseRequest) (*fence.RaiseResponse, error) {
	r.said = append(r.said, request)
	return &fence.RaiseResponse{}, r.err
}

func (r *recorded) Lower(_ context.Context, request fence.LowerRequest) (*fence.LowerResponse, error) {
	r.said = append(r.said, request)
	return &fence.LowerResponse{}, r.err
}

func (r *recorded) Release(_ context.Context, request fence.ReleaseRequest) (*fence.ReleaseResponse, error) {
	r.said = append(r.said, request)
	return &fence.ReleaseResponse{}, r.err
}

func (r *recorded) Reconcile(_ context.Context, request fence.ReconcileRequest) (*fence.ReconcileResponse, error) {
	r.said = append(r.said, request)
	return &fence.ReconcileResponse{}, r.err
}

func (r *recorded) Standing(_ context.Context, request fence.StandingRequest) (*fence.StandingResponse, error) {
	r.said = append(r.said, request)
	if r.err != nil {
		return nil, r.err
	}
	return &fence.StandingResponse{Recorded: true}, nil
}

func TestThePeerMapsEveryCallAndKeepsItsError(t *testing.T) {
	ctx := context.Background()
	for _, failed := range []error{nil, errors.New("held")} {
		double := &recorded{err: failed}
		p := &Client{computer: double}
		for _, err := range []error{
			p.Raise(ctx, "op", "task"), p.Lower(ctx, "op"), p.Release(ctx, "task"),
			p.Reconcile(ctx, []client.FencedSummary{{OperationID: "op", TaskID: "task"}}),
		} {
			if !errors.Is(err, failed) || (failed == nil) != (err == nil) {
				t.Fatal(err, failed)
			}
		}
		if standing, err := p.Standing(ctx); !errors.Is(err, failed) || standing != (failed == nil) {
			t.Fatal(standing, err)
		}
		phase := fence.Phase{OperationID: "op", TaskID: "task"}
		want := []any{fence.RaiseRequest{Phase: phase}, fence.LowerRequest{OperationID: "op"},
			fence.ReleaseRequest{TaskID: "task"}, fence.ReconcileRequest{Unresolved: []fence.Phase{phase}},
			fence.StandingRequest{}}
		if !reflect.DeepEqual(double.said, want) {
			t.Fatal(double.said)
		}
	}
}
