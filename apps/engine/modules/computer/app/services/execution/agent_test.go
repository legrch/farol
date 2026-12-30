package execution

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestAgentReadsOnlyTheCurrentParticipant(t *testing.T) {
	f := newFixture(t)
	q := AgentQuery{OwnerID: "owner", WorkspaceID: "work", Root: "/work"}
	got, err := f.service.Agent(context.Background(), q)
	if err != nil || got.Access.Allowed() || got.Access.Commands != authority.WorkspaceCommands {
		t.Fatal(got, err)
	}
	if _, err := f.service.Agent(context.Background(), AgentQuery{OwnerID: "other", WorkspaceID: "work", Root: "/work"}); err == nil {
		t.Fatal("different owner")
	}
	f.tasks.update(func(b *authority.Binding) { b.ParticipantID = "another" })
	if _, err := f.service.Agent(context.Background(), q); err == nil {
		t.Fatal("different participant")
	}
}
