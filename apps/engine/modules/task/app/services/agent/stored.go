package agent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// StoredQuery names the binding of a stored task. Begin lets the shared server be
// started.
type StoredQuery struct {
	Binding task.Binding
	Begin   bool
}

// StoredResult is what a grant for the reading of that task stands on.
type StoredResult struct{ Candidate publication.Candidate }

// Stored proves the binding of a stored task against what is approved and on disk
// now, and the Codex that would be asked for it. The model and the projects are
// not asked of Codex: a stored task is read even where they are gone from its
// lists. The candidate carries the folder as it is measured now, since a reboot
// may renumber the volume.
func (s *Service) Stored(ctx context.Context, query StoredQuery) (*StoredResult, error) {
	binding := query.Binding
	if !binding.Valid() || binding.Provider != task.Codex || binding.ProfileID != s.d.ProfileID || binding.HostID != s.d.HostID ||
		binding.Project != binding.Writer {
		return nil, task.ErrIdentity
	}
	start, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	workspace, approved := start.Workspace(binding.Writer.Path)
	if !approved {
		return nil, task.ErrAgentWorkspace
	}
	if workspace.WorkspaceID != binding.WorkspaceID {
		return nil, task.ErrIdentity
	}
	root, err := s.d.Folders.Repository(ctx, binding.Writer.Path)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	fresh := binding
	fresh.Project, fresh.Writer = root, root
	if !binding.Same(fresh) {
		return nil, task.ErrIdentity
	}
	prepared, err := s.prepare(ctx, query.Begin)
	if err != nil {
		return nil, err
	}
	now, err := s.d.Publication.Facts(ctx)
	if err != nil {
		return nil, err
	}
	if !unmoved(start, now) || now.Refusal() != "" {
		return nil, task.ErrUnavailable
	}
	return &StoredResult{Candidate: publication.Candidate{Binding: fresh, Program: prepared.Program, Socket: prepared.Server.Socket, Server: prepared.Server.ServerIdentity,
		HostGeneration: now.HostGeneration, ComputerGeneration: now.Grant.Generation, ExpiresAt: now.Grant.ExpiresAt}}, nil
}
