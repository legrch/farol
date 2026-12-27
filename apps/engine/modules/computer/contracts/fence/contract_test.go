package fence

import (
	"context"
	"errors"
	"reflect"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// recorded is a labelled double of the fence service.
type recorded struct {
	said []any
	err  error
}

func (r *recorded) Raise(_ context.Context, cmd app.RaiseCommand) (*app.RaiseResult, error) {
	r.said = append(r.said, cmd)
	return &app.RaiseResult{}, r.err
}

func (r *recorded) Lower(_ context.Context, cmd app.LowerCommand) (*app.LowerResult, error) {
	r.said = append(r.said, cmd)
	return &app.LowerResult{}, r.err
}

func (r *recorded) Release(_ context.Context, cmd app.ReleaseCommand) (*app.ReleaseResult, error) {
	r.said = append(r.said, cmd)
	return &app.ReleaseResult{}, r.err
}

func (r *recorded) Reconcile(_ context.Context, cmd app.ReconcileCommand) (*app.ReconcileResult, error) {
	r.said = append(r.said, cmd)
	return &app.ReconcileResult{}, r.err
}

func (r *recorded) Standing(_ context.Context, query app.StandingQuery) (*app.StandingResult, error) {
	r.said = append(r.said, query)
	if r.err != nil {
		return nil, r.err
	}
	return &app.StandingResult{Recorded: true}, nil
}

func TestEveryCallReachesTheOwnerAndKeepsItsError(t *testing.T) {
	ctx := context.Background()
	for _, failed := range []error{nil, domain.ErrBusy} {
		owner := &recorded{err: failed}
		c := &Contract{owner: owner}
		phase := Phase{OperationID: "op", TaskID: "task"}
		_, raised := c.Raise(ctx, RaiseRequest{Phase: phase})
		_, lowered := c.Lower(ctx, LowerRequest{OperationID: "op"})
		_, released := c.Release(ctx, ReleaseRequest{TaskID: "task"})
		_, reconciled := c.Reconcile(ctx, ReconcileRequest{Unresolved: []Phase{phase}})
		standing, listed := c.Standing(ctx, StandingRequest{})
		if (standing != nil && standing.Recorded) != (failed == nil) {
			t.Fatal(standing)
		}
		for _, err := range []error{raised, lowered, released, reconciled, listed} {
			if !errors.Is(err, failed) || (failed == nil) != (err == nil) {
				t.Fatal(err, failed)
			}
		}
		operation := domain.Operation{ID: "op", Task: "task"}
		want := []any{app.RaiseCommand{Operation: operation}, app.LowerCommand{OperationID: "op"},
			app.ReleaseCommand{TaskID: "task"}, app.ReconcileCommand{Unresolved: []domain.Operation{operation}}, app.StandingQuery{}}
		if !reflect.DeepEqual(owner.said, want) {
			t.Fatal(owner.said)
		}
	}
}
