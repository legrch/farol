package execution

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestAgentReadsOnlyTheCurrentParticipant(t *testing.T) {
	f := newFixture(t)
	q := AgentQuery{
		OwnerID:     "owner",
		WorkspaceID: "work",
		Root:        "/work",
	}
	got, err := f.issuer.Agent(context.Background(), q)
	if err != nil || got.Access.Allowed() || got.Access.Commands != authority.WorkspaceCommands {
		t.Fatal(got, err)
	}
	if _, err := f.issuer.Agent(context.Background(), AgentQuery{
		OwnerID:     "other",
		WorkspaceID: "work",
		Root:        "/work",
	}); err == nil {
		t.Fatal("different owner")
	}
	f.tasks.update(func(b *authority.Binding) { b.ParticipantID = "another" })
	if _, err := f.issuer.Agent(context.Background(), q); err == nil {
		t.Fatal("different participant")
	}
}

func TestAgentBelowTheApprovedFolderCarriesNoCommonDirectory(t *testing.T) {
	f := newFixtureWith(t, func(a *authority.Approval) {
		a.Commands, a.Network = authority.FullCommands, authority.ApprovedNetwork
		a.Workspaces[0].GitMetadata = &authority.GitMetadata{CommonDirectory: "/work/.git"}
	})
	for _, c := range []struct {
		root    string
		common  string
		allowed bool
	}{{"/work", "/work/.git", true}, {"/work/repo", "", true}, {"/workshop", "", false}} {
		got, err := f.issuer.Agent(context.Background(), AgentQuery{
			OwnerID:     "owner",
			WorkspaceID: "work",
			Root:        c.root,
		})
		if err != nil || got.Access.Allowed() != c.allowed || got.GitCommonDirectory != c.common {
			t.Fatal(c.root, got, err)
		}
	}
}
