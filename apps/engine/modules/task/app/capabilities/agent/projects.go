package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Projects are the projects of the running Codex that an agent may work in now.
// A root that is not fit is left out without a word; none at all is an empty
// answer. Nothing of a task is sent for the list, so each failure of it is
// domain.ErrUnavailable beside its own cause.
func (c *Capability) Projects(ctx context.Context) (capabilityport.Projects, error) {
	result, err := c.listed(ctx)
	// What a proxy left behind is unknown of the proxy, and of no task.
	if errors.Is(err, domain.ErrUnknown) {
		return capabilityport.Projects{}, fmt.Errorf("%w: %v", domain.ErrUnavailable, err)
	}
	if err != nil {
		return capabilityport.Projects{}, fmt.Errorf("%w: %w", domain.ErrUnavailable, err)
	}
	return result, nil
}

func (c *Capability) listed(ctx context.Context) (capabilityport.Projects, error) {
	var none capabilityport.Projects
	start, err := c.current(ctx)
	if err != nil {
		return none, err
	}
	prepared, err := c.Prepare(ctx)
	if err != nil {
		return none, err
	}
	connection, err := c.d.Connections.Attach(ctx, clientport.CodexHost{
		Executable: prepared.Program.Path,
		SHA256:     prepared.Program.SHA256,
		Socket:     prepared.Server.Socket,
		Home:       c.d.Home,
		Server:     prepared.Server.ServerIdentity,
	})
	if err != nil {
		return none, err
	}
	result, err := c.survey(ctx, start, prepared, connection)
	// A failed Close is the answer only where nothing else failed.
	if closed := connection.Close(); closed != nil && err == nil {
		return none, closed
	}
	return result, err
}

// survey reads over one connection and leaves it open.
func (c *Capability) survey(ctx context.Context, start publication.AgentFacts, prepared Prepared, connection clientport.CodexConnection) (capabilityport.Projects, error) {
	var none capabilityport.Projects
	models, err := connection.Models(ctx)
	if err != nil {
		return none, err
	}
	selection, err := c.d.Models.Effective(ctx, capabilityport.EffectiveParams{
		Config: start.Policy,
		Models: models,
	})
	if err != nil {
		return none, err
	}
	listed, err := connection.Projects(ctx)
	if err != nil {
		return none, err
	}
	candidates, err := c.candidates(ctx, start, selection, listed)
	if err != nil {
		return none, err
	}
	if err := connection.Same(ctx); err != nil {
		return none, err
	}
	now, err := c.d.Publication.Facts(ctx)
	if err != nil {
		return none, err
	}
	if !unmoved(start, now) || !slices.Equal(start.Policy, now.Policy) || now.Refusal() != "" {
		return none, domain.ErrUnavailable
	}
	for i := range candidates {
		candidates[i].Program = prepared.Program
		candidates[i].Socket, candidates[i].Server = prepared.Server.Socket, prepared.Server.ServerIdentity
	}
	slices.SortFunc(candidates, func(a, b publication.Candidate) int {
		return cmp.Or(cmp.Compare(a.Binding.Project.Path, b.Binding.Project.Path), cmp.Compare(a.Binding.ProjectID, b.Binding.ProjectID))
	})
	return capabilityport.Projects{Candidates: candidates}, nil
}

// candidates proves every root that one project alone names, once.
func (c *Capability) candidates(ctx context.Context, facts publication.AgentFacts, selection source.Selection, listed []codex.Project) ([]publication.Candidate, error) {
	var effort string
	if selection.Effort != nil {
		effort = *selection.Effort
	}
	var candidates []publication.Candidate
	for _, project := range listed {
		for _, root := range codex.RootsOf(listed, project.ID) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			workspace, approved := facts.Workspace(root)
			if !approved || !project.Addressable() {
				continue
			}
			repository, err := c.d.Folders.Repository(ctx, root)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				continue
			}
			binding := task.Binding{
				Provider:     task.Codex,
				ProfileID:    c.d.ProfileID,
				HostID:       c.d.HostID,
				ProjectID:    project.ID,
				WorkspaceID:  workspace.WorkspaceID,
				Project:      repository,
				Writer:       repository,
				ModelAlias:   selection.ModelAlias,
				Model:        selection.Model,
				Effort:       effort,
				ConfigDigest: selection.ConfigSHA256,
			}
			if !binding.Valid() {
				continue
			}
			candidates = append(candidates, publication.Candidate{
				Binding:            binding,
				HostGeneration:     facts.HostGeneration,
				ComputerGeneration: facts.Grant.Generation,
				ExpiresAt:          facts.Grant.ExpiresAt,
			})
		}
	}
	return candidates, nil
}
