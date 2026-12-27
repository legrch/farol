package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestTheFactsAreTakenAsSent(t *testing.T) {
	if got := Facts(wire.ChatTaskFacts{BuildId: "b"}); got.Build != "b" || got.Settings != nil {
		t.Fatal(got)
	}
	verified := "w"
	got := Facts(wire.ChatTaskFacts{BuildId: "b", Settings: &wire.ChatTaskSettings{
		ReviewRequired: true, ComputerGeneration: "3", VerifiedWorkspaceId: &verified,
		Workspaces: []wire.ChatTaskWorkspace{{WorkspaceId: "w", Identified: true}},
	}}).Settings
	if !got.ReviewRequired || got.Account != "" || got.Generation != "3" || got.Verified != "w" ||
		len(got.Workspaces) != 1 || got.Workspaces[0] != (task.Workspace{ID: "w", Identified: true}) {
		t.Fatal(got)
	}
	if shownFiles(files(nil)) == nil {
		t.Fatal("no file is a list, not null")
	}
}
