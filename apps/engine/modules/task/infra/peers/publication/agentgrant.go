package publication

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

// AgentGrants grants an agent work on a project it may work in, and the reading
// of stored work. It reads the publication and measures; it has no way to find,
// start or ask a Codex. It is used by pointer: the grants share one window.
type AgentGrants struct {
	Agents Agents
	HostID string
	// Home is the home of the Codex that works for an agent.
	Home    string
	Scratch func(context.Context) (repo.Scratch, error)
	// Verifier makes the check of one sealed authority.
	Verifier func() codexclient.SelectionVerifier
	Now      func() time.Time
	// Retained remembers what was granted for the owner's stop. Nil remembers
	// nothing.
	Retained *Retained

	mu     sync.Mutex
	window window
}

var _ capability.AgentGrants = (*AgentGrants)(nil)

// Execute is the grant of work on the candidate under the publication as it is
// now. Its authority reads the publication anew at every check.
func (g *AgentGrants) Execute(ctx context.Context, candidate publication.Candidate) (*capability.HandoffGrant, error) {
	if g.Scratch == nil || g.Verifier == nil || g.Now == nil {
		return nil, domain.ErrUnavailable
	}
	root, err := g.Scratch(ctx)
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	origin := g.Agents.Publication.Origin()
	first, err := g.fit(ctx, origin, candidate)
	if err != nil {
		return nil, classified(err)
	}
	from := g.from()
	read := func(ctx context.Context) (codexclient.AuthoritySnapshot, error) {
		var none codexclient.AuthoritySnapshot
		facts, err := g.fit(ctx, origin, candidate)
		if err != nil {
			return none, err
		}
		if facts.Host != first.Host || !bytes.Equal(facts.Policy, first.Policy) {
			return none, domain.ErrIdentity
		}
		// A scratch that was replaced makes another selection, which the
		// authority refuses.
		scratch, err := g.Scratch(ctx)
		if err != nil {
			return none, domain.ErrUnavailable
		}
		return g.composed(candidate, from, scratch), nil
	}
	snapshot := g.composed(candidate, from, root)
	authority, err := codexclient.NewSelectionAuthority(codexclient.SelectionAuthorityOptions{Selected: snapshot, ReadCurrent: read, Verifier: g.Verifier(), Now: g.Now})
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	g.Retained.retain(snapshot, agent, g.Now())
	selected := snapshot.Selection
	return &capability.HandoffGrant{
		ComputerGeneration: snapshot.ComputerGeneration, Origin: origin, Selection: snapshot.Profile(), Authority: authority, RecheckJournal: authority.RecheckJournal,
		Sandbox: selected.Sandbox, ApprovalPolicy: selected.ApprovalPolicy, ExpiresAt: selected.ExpiresAt,
		See: true, Control: true, Capabilities: proven(snapshot),
	}, nil
}

// fit reads the facts and holds the candidate against them.
func (g *AgentGrants) fit(ctx context.Context, origin codex.ProfileOrigin, candidate publication.Candidate) (publication.AgentFacts, error) {
	var none publication.AgentFacts
	facts, err := g.facts(ctx, origin, candidate.Binding)
	if err != nil {
		return none, err
	}
	switch facts.Refusal() {
	case "":
	case domain.ErrFullAccess.Error():
		return none, domain.ErrFullAccess
	case domain.ErrAgentWorkspace.Error():
		return none, domain.ErrAgentWorkspace
	default:
		return none, domain.ErrUnavailable
	}
	binding := candidate.Binding
	workspace, approved := facts.Workspace(binding.Writer.Path)
	switch {
	case !approved:
		return none, domain.ErrAgentWorkspace
	case workspace.WorkspaceID != binding.WorkspaceID, binding.Project != binding.Writer,
		facts.HostGeneration != candidate.HostGeneration, facts.Grant.Generation != candidate.ComputerGeneration,
		candidate.Socket != codex.ControlSocket(g.Home):
		return none, domain.ErrIdentity
	// The proven server has to be the one at the path still: a replaced one ends
	// the grant, and the next look prepares anew.
	case candidate.Server == (codex.ServerIdentity{}), codexclient.ServerOf(candidate.Socket) != candidate.Server:
		return none, domain.ErrIdentity
	case candidate.Program.Joined().Delegable() != nil:
		return none, domain.ErrUnavailable
	}
	return facts, nil
}

// composed is the snapshot of the candidate over the window, with the server
// that was proven for it.
func (g *AgentGrants) composed(candidate publication.Candidate, from time.Time, scratch repo.Scratch) codexclient.AuthoritySnapshot {
	program := candidate.Program.Joined()
	control := func(kind string, witness codex.Witness) *publication.Control {
		return &publication.Control{Kind: kind, Protocol: program.Protocol, BaseSchemaSHA256: witness.BaseSchemaSHA256, SchemaSHA256: witness.SchemaSHA256}
	}
	// Join is for a saved route: it asks for a source that was approved by hand,
	// for a folder that is the workspace itself and for its history.
	composed := &publication.Publication{
		FullShell: true, Binding: candidate.Binding,
		ExecutablePath: program.Path, ExecutableSHA256: program.SHA256,
		SocketPath: candidate.Socket, ExpectedCodexHome: g.Home,
		Protocol: program.Protocol, SchemaSHA256: program.Handoff.SchemaSHA256,
		Sandbox: publication.AgentSandbox, ApprovalPolicy: publication.AgentApproval,
		GrantedAt: from, ExpiresAt: from.Add(stopWindow),
		HostGeneration: candidate.HostGeneration, ComputerGeneration: candidate.ComputerGeneration,
		GrantHostGeneration: candidate.HostGeneration, GrantComputerGeneration: candidate.ComputerGeneration,
		VerifiedComputerGeneration: candidate.ComputerGeneration, VerifiedWorkspaceID: candidate.Binding.WorkspaceID,
		Access: string(codexclient.WorkspaceWrite), Measured: true,
		Message: control(codex.MessageKind, program.Message), Interrupt: control(codex.InterruptKind, program.Interrupt),
	}
	if program.Followup.Supported() {
		composed.Followup = &publication.Followup{Kind: codex.FollowupKind, Protocol: program.Protocol,
			BaseSchemaSHA256: program.Followup.BaseSchemaSHA256, SchemaSHA256: program.Followup.SchemaSHA256}
	}
	return codexclient.Published(composed).WithRoute(g.HostID, scratch.Path).
		WithScratchIdentity(scratch.Device, scratch.Inode).WithServer(candidate.Server)
}

// Journal is the grant to read the stored work of a binding, under any approval
// that lets its folder be read. Its selection names no program, so no client can
// be made of it.
func (g *AgentGrants) Journal(ctx context.Context, binding task.Binding) (*capability.HandoffGrant, error) {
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
		folders := codexclient.Folders{}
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
	return &capability.HandoffGrant{
		ComputerGeneration: first.Grant.Generation, Origin: origin,
		Selection: codexclient.ProfileSelection{Selection: codexclient.Selection{Binding: binding}},
		Authority: journalOnly{}, RecheckJournal: recheck,
		ExpiresAt: from.Add(stopWindow), See: true, Stored: true,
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

// facts reads what the publication of the origin says to agents, for a binding
// of its profile and of this host.
func (g *AgentGrants) facts(ctx context.Context, origin codex.ProfileOrigin, binding task.Binding) (publication.AgentFacts, error) {
	var none publication.AgentFacts
	facts, err := g.Agents.Facts(ctx)
	if err != nil {
		return none, err
	}
	if g.Agents.Publication.Origin() != origin || binding.Provider != task.Codex || binding.ProfileID != origin.ProfileID || binding.HostID != g.HostID {
		return none, domain.ErrIdentity
	}
	return facts, nil
}

// from is where the window of a new grant begins. A grant keeps it.
func (g *AgentGrants) from() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.window.start(g.Now())
}

// classified keeps the refusals a caller can act on and says of anything else
// that there is no grant.
func classified(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{domain.ErrFullAccess, domain.ErrAgentWorkspace, domain.ErrIdentity} {
		if errors.Is(err, known) {
			return known
		}
	}
	return domain.ErrUnavailable
}

// journalOnly is the authority of a grant that reads stored work alone.
type journalOnly struct{}

func (journalOnly) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return task.Binding{}, domain.ErrUnavailable
}

func (journalOnly) Recheck(context.Context, task.Binding) error {
	return domain.ErrUnavailable
}
