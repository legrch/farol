package agent

import (
	"cmp"
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ProjectsQuery struct{}

// ProjectsResult lists by root path, then by project ID. Partial says that more
// were left out only because the list is full.
type ProjectsResult struct {
	Candidates []publication.Candidate
	Partial    bool
}

// Projects are the projects of the running Codex that an agent may work in now.
// A root that is not fit is left out without a word; none at all is an empty
// answer.
func (s *Service) Projects(ctx context.Context, _ ProjectsQuery) (*ProjectsResult, error) {
	start, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	prepared, err := s.Prepare(ctx, PrepareQuery{})
	if err != nil {
		return nil, err
	}
	connection, err := s.d.Connections.Attach(ctx, client.CodexHost{Executable: prepared.Program.Path, SHA256: prepared.Program.SHA256,
		Socket: prepared.Server.Socket, Home: s.d.Home,
		Server: prepared.Server.ServerIdentity})
	if err != nil {
		return nil, err
	}
	result, err := s.survey(ctx, start, prepared, connection)
	// A failed Close is the answer only where nothing else failed.
	if closed := connection.Close(); closed != nil && err == nil {
		return nil, closed
	}
	return result, err
}

// survey reads over one connection and leaves it open.
func (s *Service) survey(ctx context.Context, start publication.AgentFacts, prepared *PrepareResult, connection client.CodexConnection) (*ProjectsResult, error) {
	models, err := connection.Models(ctx)
	if err != nil {
		return nil, err
	}
	selection, err := s.d.Models.Effective(ctx, start.Policy, models)
	if err != nil {
		return nil, err
	}
	listed, err := connection.Projects(ctx)
	if err != nil {
		return nil, err
	}
	candidates, err := s.candidates(ctx, start, selection, listed)
	if err != nil {
		return nil, err
	}
	if err := connection.Same(ctx); err != nil {
		return nil, err
	}
	now, err := s.d.Publication.Facts(ctx)
	if err != nil {
		return nil, err
	}
	if !unmoved(start, now) || !slices.Equal(start.Policy, now.Policy) || now.Refusal() != "" {
		return nil, task.ErrUnavailable
	}
	for i := range candidates {
		candidates[i].Program = prepared.Program
		candidates[i].Socket, candidates[i].Server = prepared.Server.Socket, prepared.Server.ServerIdentity
	}
	slices.SortFunc(candidates, func(a, b publication.Candidate) int {
		return cmp.Or(cmp.Compare(a.Binding.Project.Path, b.Binding.Project.Path), cmp.Compare(a.Binding.ProjectID, b.Binding.ProjectID))
	})
	kept := min(len(candidates), maximumCandidates)
	return &ProjectsResult{Candidates: candidates[:kept], Partial: kept < len(candidates)}, nil
}

const maximumCandidates = 100

// candidates proves every root that one project alone names, once.
func (s *Service) candidates(ctx context.Context, facts publication.AgentFacts, selection source.Selection, listed []codex.Project) ([]publication.Candidate, error) {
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
			repository, err := s.d.Folders.Repository(ctx, root)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				continue
			}
			binding := task.Binding{Provider: task.Codex, ProfileID: s.d.ProfileID, HostID: s.d.HostID,
				ProjectID: project.ID, WorkspaceID: workspace.WorkspaceID, Project: repository, Writer: repository,
				ModelAlias: selection.ModelAlias, Model: selection.Model, Effort: effort, ConfigDigest: selection.ConfigSHA256}
			if !binding.Valid() {
				continue
			}
			candidates = append(candidates, publication.Candidate{Binding: binding, HostGeneration: facts.HostGeneration,
				ComputerGeneration: facts.Grant.Generation, ExpiresAt: facts.Grant.ExpiresAt})
		}
	}
	return candidates, nil
}
