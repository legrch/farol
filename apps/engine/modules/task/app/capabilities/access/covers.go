package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Covers asks the party about the folder of the grant.
func (c *Capability) Covers(ctx context.Context, input capabilityport.CoversParams) (bool, error) {
	by, g := input.Party, input.Grant

	// Control may reach a turn that writes, whatever the sandbox of this grant.
	sandbox := g.Sandbox
	if g.Control {
		sandbox = publication.AgentSandbox
	}
	return c.asks(ctx, by, publication.AgentProject{
		OwnerID:    g.Origin.OwnerID,
		Generation: g.ComputerGeneration,
		Sandbox:    sandbox,
		Stored:     g.Stored,
	},
		g.Selection.Binding())
}

// asks puts the question of one folder, that of the binding, to the party.
func (c *Capability) asks(ctx context.Context, by capabilityport.HandoffParty, project publication.AgentProject, b task.Binding) (bool, error) {
	if by.Project == nil {
		return false, domain.ErrUnavailable
	}
	project.WorkspaceID, project.Root, project.GitCommonDirectory = b.WorkspaceID, b.Writer.Path, b.Writer.GitCommonDirectory
	if b.Project.GitCommonDirectory != project.GitCommonDirectory {
		return false, domain.ErrUnavailable
	}
	return by.Project.AdmitProject(ctx, project)
}
