package access_test

import (
	"context"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestObservingTakesTheRouteWhileItCoversTheBindingAndElseAnAgent(t *testing.T) {
	e := handofffixture.Start(t)
	w := e.Ways()
	e.Published = nil
	ctx, binding := context.Background(), e.Grant.Selection.Binding()
	if grant, err := e.Access.Observing(ctx, capabilityport.ObservingParams{
		Route:   e.Saved,
		Binding: binding,
		Begin:   true,
	}); err != nil || !grant.Control || w.Looks() != 0 {
		t.Fatal(grant, err, w.Looks())
	}
	e.Grant.Control = false
	for _, begin := range []bool{false, true} {
		if grant, err := e.Access.Observing(ctx, capabilityport.ObservingParams{
			Route:   e.Saved,
			Binding: binding,
			Begin:   begin,
		}); err != nil || !grant.Control || grant.ApprovalPolicy != "never" {
			t.Fatal(grant, err)
		}
	}
	if !slices.Equal(w.Begins, []bool{false, true}) {
		t.Fatal(w.Begins)
	}
	w.Missing = func(task.Binding) error { return domain.ErrState }
	if _, err := e.Access.Observing(ctx, capabilityport.ObservingParams{
		Route:   e.Saved,
		Binding: binding,
		Begin:   true,
	}); err != domain.ErrState {
		t.Fatal(err)
	}
}
