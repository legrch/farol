package access_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestARouteIsTheSavedOneWhileItCoversTheBindingAndElseAnAgents(t *testing.T) {
	e := handofffixture.Start(t)
	w := e.Ways()
	e.Published = nil
	ctx, binding := context.Background(), e.Grant.Selection.Binding()
	route, err := e.Access.Route(ctx, capabilityport.RouteParams{
		Saved:   e.Saved,
		Binding: binding,
		Begin:   false,
	})
	if err != nil || route != capabilityport.HandoffGrants(e.Saved) || w.Looks() != 0 {
		t.Fatal(route, err, w.Looks())
	}
	other := binding
	other.ProjectID = "another"
	for name, c := range map[string]struct {
		saved   capabilityport.HandoffGrants
		binding task.Binding
	}{
		"no route":        {nil, binding},
		"another binding": {e.Saved, other},
	} {
		route, err := e.Access.Route(ctx, capabilityport.RouteParams{
			Saved:   c.saved,
			Binding: c.binding,
			Begin:   true,
		})
		if err != nil {
			t.Fatal(name, err)
		}
		if grant, err := route.Current(ctx); err != nil || !grant.Selection.Binding().Same(c.binding) || grant.ApprovalPolicy != "never" {
			t.Fatal(name, grant, err)
		}
	}
	w.Missing = func(task.Binding) error { return domain.ErrState }
	if _, err := e.Access.Route(ctx, capabilityport.RouteParams{
		Saved:   nil,
		Binding: binding,
		Begin:   true,
	}); err != domain.ErrState {
		t.Fatal(err)
	}
}
