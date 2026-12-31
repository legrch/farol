package task_test

import (
	"context"
	"testing"

	execution "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
)

type agentAnswer struct {
	common   string
	commands authority.Commands
}

func (a agentAnswer) Agent(context.Context, execution.AgentQuery) (*execution.AgentResult, error) {
	return &execution.AgentResult{Generation: 1, GitCommonDirectory: a.common,
		Access: authority.AgentAccess{Commands: a.commands, ShellVerified: true, Access: authority.WriteAccess}}, nil
}

// An answer without a common directory, as for a repository below the approved
// folder, is admitted for reading under any commands and for control only with
// full ones. A named one has to be the proven one. Only full commands cover a
// sandbox.
func TestTaskControlsAnAgentAnswerWithoutCommonDirectoryOnlyWithFullCommands(t *testing.T) {
	const full, workspace = authority.FullCommands, authority.WorkspaceCommands
	for _, c := range []struct {
		answer, asked    string
		commands         authority.Commands
		covered, refused bool
	}{
		{"/work/.git", "/work/.git", full, true, false},
		{"", "/work/repo/.git", full, true, false},
		{"/other/.git", "/work/repo/.git", full, false, true},
		{"", "", full, false, true},
		{"/work/.git", "/work/.git", workspace, false, false},
		{"", "/work/repo/.git", workspace, false, false},
		{"/other/.git", "/work/repo/.git", workspace, false, true},
	} {
		project := approvalpeer.Project(approvalct.New(agentAnswer{c.answer, c.commands}))
		got, err := project(context.Background(), publication.AgentProject{OwnerID: "owner", Generation: 1, WorkspaceID: "work", Root: "/work/repo", GitCommonDirectory: c.asked, Sandbox: "read-only"})
		if got != c.covered || c.refused != (err != nil) || err != nil && err != task.ErrUnavailable {
			t.Fatal(c, got, err)
		}
	}
}
