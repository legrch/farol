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

type agentAnswer struct{ common string }

func (a agentAnswer) Agent(context.Context, execution.AgentQuery) (*execution.AgentResult, error) {
	return &execution.AgentResult{Generation: 1, GitCommonDirectory: a.common,
		Access: authority.AgentAccess{Commands: authority.FullCommands, ShellVerified: true, Access: authority.WriteAccess}}, nil
}

// An answer without a common directory, as for a repository below the approved
// folder, matches no route.
func TestTaskRefusesAnAgentAnswerWithoutCommonDirectory(t *testing.T) {
	for _, c := range []struct {
		answer, asked string
		covered       bool
	}{{"/work/.git", "/work/.git", true}, {"", "/work/repo/.git", false}, {"", "", false}} {
		project := approvalpeer.Project(approvalct.New(agentAnswer{c.answer}))
		got, err := project(context.Background(), publication.AgentProject{OwnerID: "owner", Generation: 1, WorkspaceID: "work", Root: "/work/repo", GitCommonDirectory: c.asked, Sandbox: "read-only"})
		if got != c.covered || c.covered != (err == nil) || err != nil && err != task.ErrUnavailable {
			t.Fatal(c, got, err)
		}
	}
}
