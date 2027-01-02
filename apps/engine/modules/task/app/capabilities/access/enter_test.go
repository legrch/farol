package access_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestEnterAsksTheCallerFirstAndGivesControlWithTheFolder(t *testing.T) {
	e := handofffixture.Start(t)
	ctx := context.Background()
	refused := func(context.Context) error { return domain.ErrState }
	for name, caller := range map[string]capabilityport.HandoffCaller{
		"no caller": nil,
		"refused":   refused,
	} {
		if grant, err := e.Access.Enter(ctx, e.Party(caller)); grant != nil || err == nil {
			t.Fatal(name, grant, err)
		}
	}
	if e.Reads != 0 {
		t.Fatal("read for a caller that may not see", e.Reads)
	}
	for control, may := range map[bool]bool{
		true:  true,
		false: false,
	} {
		e.Project = func(context.Context, publication.AgentProject) (bool, error) { return may, nil }
		if grant, err := e.Access.Enter(ctx, e.Party(handofffixture.Allowed)); err != nil || grant.Control != control {
			t.Fatal(may, grant, err)
		}
	}
}

func TestTheSavedRouteOfAFolderThatMayNotBeReadIsUnavailable(t *testing.T) {
	e := handofffixture.Start(t)
	e.Project = func(context.Context, publication.AgentProject) (bool, error) { return false, domain.ErrAgentWorkspace }
	if _, err := e.Access.Enter(context.Background(), e.Party(handofffixture.Allowed)); err != domain.ErrUnavailable {
		t.Fatal(err)
	}
}
