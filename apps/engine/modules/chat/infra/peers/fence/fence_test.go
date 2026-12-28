package fence

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

// recorded is a labelled double of Computer's fence contract.
type recorded struct {
	said []any
	err  error
}

func (r *recorded) Raise(_ context.Context, request computer.RaiseRequest) (*computer.RaiseResponse, error) {
	r.said = append(r.said, request)
	return &computer.RaiseResponse{}, r.err
}

func (r *recorded) Lower(_ context.Context, request computer.LowerRequest) (*computer.LowerResponse, error) {
	r.said = append(r.said, request)
	return &computer.LowerResponse{}, r.err
}

func (r *recorded) Release(_ context.Context, request computer.ReleaseRequest) (*computer.ReleaseResponse, error) {
	r.said = append(r.said, request)
	return &computer.ReleaseResponse{}, r.err
}

func (r *recorded) Reconcile(_ context.Context, request computer.ReconcileRequest) (*computer.ReconcileResponse, error) {
	r.said = append(r.said, request)
	return &computer.ReconcileResponse{}, r.err
}

func (r *recorded) Standing(_ context.Context, request computer.StandingRequest) (*computer.StandingResponse, error) {
	r.said = append(r.said, request)
	if r.err != nil {
		return nil, r.err
	}
	return &computer.StandingResponse{Recorded: true}, nil
}

func TestThePeerMapsEveryCallAndKeepsItsError(t *testing.T) {
	ctx := context.Background()
	for _, failed := range []error{nil, errors.New("held")} {
		double := &recorded{err: failed}
		p := &Peer{computer: double}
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
		phase := computer.Phase{OperationID: "op", TaskID: "task"}
		want := []any{computer.RaiseRequest{Phase: phase}, computer.LowerRequest{OperationID: "op"},
			computer.ReleaseRequest{TaskID: "task"}, computer.ReconcileRequest{Unresolved: []computer.Phase{phase}},
			computer.StandingRequest{}}
		if !reflect.DeepEqual(double.said, want) {
			t.Fatal(double.said)
		}
	}
}
