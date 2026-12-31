package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Covers asks the party about the folder of the grant.
func (c *Capability) Covers(ctx context.Context, by capability.HandoffParty, g *capability.HandoffGrant) (bool, error) {
	if by.Project == nil {
		return false, task.ErrUnavailable
	}
	b := g.Selection.Binding()
	project := publication.AgentProject{
		OwnerID: g.Origin.OwnerID, Generation: g.ComputerGeneration, WorkspaceID: b.WorkspaceID,
		Root: b.Writer.Path, GitCommonDirectory: b.Writer.GitCommonDirectory, Sandbox: g.Sandbox, Stored: g.Stored,
	}
	if b.Project.GitCommonDirectory != project.GitCommonDirectory {
		return false, task.ErrUnavailable
	}
	return by.Project(ctx, project)
}
