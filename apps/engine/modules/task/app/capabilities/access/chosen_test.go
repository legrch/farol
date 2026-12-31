package access_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestAChosenRouteGrantsTheCandidate(t *testing.T) {
	e := handofffixture.Start(t)
	binding := e.Grant.Selection.Binding()
	grant, err := e.Access.Chosen(publication.Candidate{Binding: binding}).Current(context.Background())
	if err != nil || grant.Selection.Binding() != binding || e.Executes != 1 {
		t.Fatal(grant, err, e.Executes)
	}
}
