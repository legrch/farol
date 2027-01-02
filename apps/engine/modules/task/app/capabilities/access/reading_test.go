package access_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestAReadingGrantHasNoControlAndSaysWhyItIsRefused(t *testing.T) {
	e := handofffixture.Start(t)
	ctx, by := context.Background(), e.Party(handofffixture.Allowed)
	binding := e.Grant.Selection.Binding()
	grant, err := e.Access.Reading(ctx, capabilityport.ReadingParams{
		Party:   by,
		Binding: binding,
	})
	if err != nil || grant.Control || !grant.See {
		t.Fatal(grant, err)
	}
	e.Recheck = domain.ErrIdentity
	if _, err := e.Access.Reading(ctx, capabilityport.ReadingParams{
		Party:   by,
		Binding: binding,
	}); err != domain.ErrIdentity {
		t.Fatal(err)
	}
	other := binding
	other.Model = "another"
	if _, err := e.Access.Reading(ctx, capabilityport.ReadingParams{
		Party:   by,
		Binding: other,
	}); err != domain.ErrIdentity {
		t.Fatal(err)
	}
}
