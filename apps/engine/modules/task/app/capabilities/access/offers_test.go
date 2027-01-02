package access_test

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestOffersAsksTheParticipantAboutTheFolderOfTheCandidate(t *testing.T) {
	e := handofffixture.Start(t)
	candidate := handofffixture.Candidate(e.Grant.Selection.Binding(), 3, e.Grant.ExpiresAt)
	var asked publication.AgentProject
	by := e.Party(handofffixture.Allowed)
	by.Project = handofffixture.Admitting(func(_ context.Context, q publication.AgentProject) (bool, error) {
		asked = q
		return true, nil
	})
	if offered, err := e.Access.Offers(context.Background(), capabilityport.OffersParams{
		Party:     by,
		Candidate: candidate,
	}); !offered || err != nil {
		t.Fatal(offered, err)
	}
	if asked.OwnerID != "owner" || asked.Generation != 3 || asked.WorkspaceID != "workspace" || asked.Root != "/fixture/project" ||
		asked.GitCommonDirectory != candidate.Binding.Writer.GitCommonDirectory || asked.Sandbox != publication.AgentSandbox || asked.Stored {
		t.Fatal(asked)
	}
	by.Project = nil
	if _, err := e.Access.Offers(context.Background(), capabilityport.OffersParams{
		Party:     by,
		Candidate: candidate,
	}); err != domain.ErrUnavailable {
		t.Fatal("offered without a participant", err)
	}
}
