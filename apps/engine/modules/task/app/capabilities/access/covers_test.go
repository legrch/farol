package access_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestCoversAsksAGrantWithControlForWriteAccess(t *testing.T) {
	e := handofffixture.Start(t)
	var asked publication.AgentProject
	by := e.Party(handofffixture.Allowed)
	by.Project = handofffixture.Admitting(func(_ context.Context, q publication.AgentProject) (bool, error) {
		asked = q
		return true, nil
	})
	for control, want := range map[bool]string{
		true:  "workspace-write",
		false: "read-only",
	} {
		grant := e.Grant
		grant.Sandbox, grant.Control = "read-only", control
		if _, err := e.Access.Covers(context.Background(), capabilityport.CoversParams{
			Party: by,
			Grant: &grant,
		}); err != nil || asked.Sandbox != want {
			t.Fatal(control, asked.Sandbox, err)
		}
	}
}

func TestCoversAsksTheParticipantAboutTheFolderOfTheGrant(t *testing.T) {
	e := handofffixture.Start(t)
	grant := e.Grant
	grant.ComputerGeneration = 3
	var asked publication.AgentProject
	by := e.Party(handofffixture.Allowed)
	by.Project = handofffixture.Admitting(func(_ context.Context, q publication.AgentProject) (bool, error) {
		asked = q
		return true, nil
	})
	if control, err := e.Access.Covers(context.Background(), capabilityport.CoversParams{
		Party: by,
		Grant: &grant,
	}); !control || err != nil {
		t.Fatal(control, err)
	}
	if asked.OwnerID != "owner" || asked.Generation != 3 || asked.WorkspaceID != "workspace" || asked.Root != "/fixture/project" || asked.Sandbox != "workspace-write" {
		t.Fatal(asked)
	}
	by.Project = nil
	if _, err := e.Access.Covers(context.Background(), capabilityport.CoversParams{
		Party: by,
		Grant: &grant,
	}); err != domain.ErrUnavailable {
		t.Fatal("covered without a participant", err)
	}
}
