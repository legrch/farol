package access_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestRereadSaysWhyAReadingGrantNoLongerHolds(t *testing.T) {
	e := handofffixture.Start(t)
	ctx, by := context.Background(), e.Party(handofffixture.Allowed)
	grant, err := e.Access.Reading(ctx, by, e.Grant.Selection.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Access.Reread(ctx, by, grant); err != nil {
		t.Fatal(err)
	}
	e.Recheck = domain.ErrState
	if err := e.Access.Reread(ctx, by, grant); err != domain.ErrState {
		t.Fatal(err)
	}
	e.Recheck = nil
	grant.ExpiresAt = e.Now()
	if err := e.Access.Reread(ctx, by, grant); err != domain.ErrUnavailable {
		t.Fatal(err)
	}
}
