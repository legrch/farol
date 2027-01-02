package claude

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestClaudeIdentity(t *testing.T) {
	c := compose(&approvalGate{})
	c.Refresh(t.Context(), withClaude(t, authority.WorkspaceCommands))
	expectClaude(t, c, authority.WorkspaceCommands)
	owner := rawComputer()
	computer := rawComputer()
	generation := rawComputer()
	owner.OwnerID = "another"
	computer.ComputerID = folderID
	generation.Generation++
	for _, raw := range []authority.Approval{owner, computer, generation} {
		if got := c.Project(raw); got != nil {
			t.Fatalf("accepted another identity %+v", raw)
		}
	}
}
