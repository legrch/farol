package task

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/domain/task"
)

func TestTheFactsAreTakenAsSent(t *testing.T) {
	if got := taken(wire.ChatTaskFacts{BuildId: "b"}); got.Build != "b" || got.Settings != nil {
		t.Fatal(got)
	}
	verified := "w"
	got := taken(wire.ChatTaskFacts{BuildId: "b", Settings: &wire.ChatTaskSettings{
		ReviewRequired: true, ComputerGeneration: "3", VerifiedWorkspaceId: &verified,
		Workspaces: []wire.ChatTaskWorkspace{{WorkspaceId: "w", Identified: true}},
	}}).Settings
	if !got.ReviewRequired || got.Account != "" || got.Generation != "3" || got.Verified != "w" ||
		len(got.Workspaces) != 1 || got.Workspaces[0] != (task.Workspace{ID: "w", Identified: true}) {
		t.Fatal(got)
	}
	if files(nil) == nil {
		t.Fatal("no file is a list, not null")
	}
}
