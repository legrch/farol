package fence

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// recorded is a labelled double of the fence capability.
type recorded struct {
	said []any
	err  error
}

func (r *recorded) Raise(_ context.Context, operation fence.Operation) error {
	r.said = append(r.said, []any{"raise", operation})
	return r.err
}

func (r *recorded) Lower(_ context.Context, operationID string) error {
	r.said = append(r.said, []any{"lower", operationID})
	return r.err
}

func (r *recorded) Release(_ context.Context, taskID string) error {
	r.said = append(r.said, []any{"release", taskID})
	return r.err
}

func (r *recorded) Reconcile(_ context.Context, unresolved []fence.Operation) error {
	r.said = append(r.said, []any{"reconcile", unresolved})
	return r.err
}

func (r *recorded) Standing(context.Context) (bool, error) {
	r.said = append(r.said, []any{"standing"})
	return r.err == nil, r.err
}

func TestEveryCallReachesTheOwnerAndKeepsItsError(t *testing.T) {
	ctx := context.Background()
	for _, failed := range []error{nil, domain.ErrFenceBusy} {
		owner := &recorded{err: failed}
		c := &Server{owner: owner}
		phase := Phase{
			OperationID: "op",
			TaskID:      "task",
		}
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
		operation := fence.Operation{
			ID:   "op",
			Task: "task",
		}
		want := []any{[]any{"raise", operation}, []any{"lower", "op"}, []any{"release", "task"},
			[]any{"reconcile", []fence.Operation{operation}}, []any{"standing"}}
		if !reflect.DeepEqual(owner.said, want) {
			t.Fatal(owner.said)
		}
	}
}
