package agent

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Stored proves the binding of a stored task against what is approved and on disk
// now, and the Codex that would be asked for it. The model and the projects are
// not asked of Codex: a stored task is read even where they are gone from its
// lists. The candidate carries the folder as it is measured now, since a reboot
// may renumber the volume. Unless begin is set, no Codex is started for it.
func (c *Capability) Stored(ctx context.Context, input capabilityport.StoredParams) (publication.Candidate, error) {
	binding, begin := input.Binding, input.Begin

	var none publication.Candidate
	if c.life == nil {
		return none, domain.ErrUnavailable
	}
	if !binding.Valid() || binding.Provider != task.Codex || binding.ProfileID != c.d.ProfileID || binding.HostID != c.d.HostID ||
		binding.Project != binding.Writer {
		return none, domain.ErrIdentity
	}
	start, err := c.current(ctx)
	if err != nil {
		return none, err
	}
	workspace, approved := start.Workspace(binding.Writer.Path)
	if !approved {
		return none, domain.ErrAgentWorkspace
	}
	if workspace.WorkspaceID != binding.WorkspaceID {
		return none, domain.ErrIdentity
	}
	root, err := c.d.Folders.Repository(ctx, binding.Writer.Path)
	if ctx.Err() != nil {
		return none, ctx.Err()
	}
	if err != nil {
		return none, err
	}
	fresh := binding
	fresh.Project, fresh.Writer = root, root
	if !binding.Same(fresh) {
		return none, domain.ErrIdentity
	}
	prepared, err := c.prepare(ctx, begin)
	if err != nil {
		return none, err
	}
	now, err := c.d.Publication.Facts(ctx)
	if err != nil {
		return none, err
	}
	if !unmoved(start, now) || now.Refusal() != "" {
		return none, domain.ErrUnavailable
	}
	return publication.Candidate{
		Binding:            fresh,
		Program:            prepared.Program,
		Socket:             prepared.Server.Socket,
		Server:             prepared.Server.ServerIdentity,
		HostGeneration:     now.HostGeneration,
		ComputerGeneration: now.Grant.Generation,
		ExpiresAt:          now.Grant.ExpiresAt,
	}, nil
}
