package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	gitclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/git"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Journal is the grant to read the stored work of a binding, under any approval
// that lets its folder be read. Its selection names no program, so no client can
// be made of it.
func (g *AgentGrants) Journal(ctx context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	if g.Now == nil {
		return nil, domain.ErrUnavailable
	}
	origin := g.Agents.Publication.Origin()
	first, err := g.stored(ctx, origin, binding)
	if err != nil {
		return nil, classified(err)
	}
	from := g.from()
	current := func(ctx context.Context) error {
		if now := g.Now(); now.Before(from) || !now.Before(from.Add(stopWindow)) {
			return domain.ErrUnavailable
		}
		facts, err := g.stored(ctx, origin, binding)
		if err == nil && facts.Grant.Generation != first.Grant.Generation {
			err = domain.ErrIdentity
		}
		return err
	}
	recheck := func(ctx context.Context, asked task.Binding) error {
		if asked != binding {
			return domain.ErrIdentity
		}
		if err := current(ctx); err != nil {
			return classified(err)
		}
		// The boundary's VerifyJournal asks for a whole selection; these are
		// the folders it checks. A folder is bound by its path and Git common
		// directory: a reboot may renumber the volume, so the device and inode
		// are those of today. A linked worktree of a saved route stays readable.
		folders := gitclient.Client{}
		for _, folder := range []task.Root{binding.Project, binding.Writer} {
			now, err := folders.Measure(folder.Path)
			if err != nil {
				return domain.ErrIdentity
			}
			now.GitCommonDirectory = folder.GitCommonDirectory
			if err := folders.Shares(ctx, now); err != nil {
				return classified(err)
			}
		}
		return classified(current(ctx))
	}
	return &capabilityport.HandoffGrant{
		ComputerGeneration: first.Grant.Generation,
		Origin:             origin,
		Selection:          selectionclient.ProfileSelection{Selection: selectionclient.Selection{Binding: binding}},
		Authority:          journalOnly{},
		RecheckJournal:     recheck,
		ExpiresAt:          from.Add(stopWindow),
		See:                true,
		Stored:             true,
	}, nil
}

// stored reads the facts and holds them against a binding whose stored work is
// asked for.
func (g *AgentGrants) stored(ctx context.Context, origin codex.ProfileOrigin, binding task.Binding) (publication.AgentFacts, error) {
	var none publication.AgentFacts
	facts, err := g.facts(ctx, origin, binding)
	if err != nil {
		return none, err
	}
	workspace, approved := facts.ReadableWorkspace(binding.Writer.Path)
	switch {
	case facts.Grant.Generation == 0:
		return none, domain.ErrUnavailable
	case !approved:
		return none, domain.ErrAgentWorkspace
	case workspace.WorkspaceID != binding.WorkspaceID:
		return none, domain.ErrIdentity
	}
	return facts, nil
}

// journalOnly is the authority of a grant that reads stored work alone.
type journalOnly struct{}

func (journalOnly) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return task.Binding{}, domain.ErrUnavailable
}

func (journalOnly) Recheck(context.Context, task.Binding) error {
	return domain.ErrUnavailable
}
