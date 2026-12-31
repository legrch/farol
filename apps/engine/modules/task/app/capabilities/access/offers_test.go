package access_test

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestOffersAsksTheParticipantAboutTheFolderOfTheCandidate(t *testing.T) {
	e := handofffixture.Start(t)
	candidate := handofffixture.Candidate(e.Grant.Selection.Binding(), 3, e.Grant.ExpiresAt)
	var asked publication.AgentProject
	by := e.Party(handofffixture.Allowed)
	by.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
		asked = q
		return true, nil
	}
	if offered, err := e.Access.Offers(context.Background(), by, candidate); !offered || err != nil {
		t.Fatal(offered, err)
	}
	if asked.OwnerID != "owner" || asked.Generation != 3 || asked.WorkspaceID != "workspace" || asked.Root != "/fixture/project" ||
		asked.GitCommonDirectory != candidate.Binding.Writer.GitCommonDirectory || asked.Sandbox != publication.AgentSandbox || asked.Stored {
		t.Fatal(asked)
	}
	by.Project = nil
	if _, err := e.Access.Offers(context.Background(), by, candidate); err != task.ErrUnavailable {
		t.Fatal("offered without a participant", err)
	}
}
