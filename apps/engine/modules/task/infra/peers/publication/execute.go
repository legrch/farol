package publication

import (
	"bytes"
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Execute is the grant of work on the candidate under the publication as it is
// now. Its authority reads the publication anew at every check.
func (g *AgentGrants) Execute(ctx context.Context, candidate publication.Candidate) (*capabilityport.HandoffGrant, error) {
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
	read := func(ctx context.Context) (selectionclient.AuthoritySnapshot, error) {
		var none selectionclient.AuthoritySnapshot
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
	authority, err := selectionclient.NewSelectionAuthority(selectionclient.SelectionAuthorityOptions{
		Selected:    snapshot,
		ReadCurrent: read,
		Verifier:    g.Verifier(),
		Now:         g.Now,
	})
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	g.Retained.retain(snapshot, agent, g.Now())
	selected := snapshot.Selection
	return &capabilityport.HandoffGrant{
		ComputerGeneration: snapshot.ComputerGeneration,
		Origin:             origin,
		Selection:          selectionclient.Profile(snapshot),
		Authority:          authority,
		RecheckJournal:     authority.RecheckJournal,
		Sandbox:            selected.Sandbox,
		ApprovalPolicy:     selected.ApprovalPolicy,
		ExpiresAt:          selected.ExpiresAt,
		See:                true,
		Control:            true,
		Capabilities:       proven(snapshot),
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
	case candidate.Server == (codex.ServerIdentity{}), boundaryclient.ServerOf(candidate.Socket) != candidate.Server:
		return none, domain.ErrIdentity
	case candidate.Program.Joined().Delegable() != nil:
		return none, domain.ErrUnavailable
	}
	return facts, nil
}

// composed is the snapshot of the candidate over the window, with the server
// that was proven for it.
func (g *AgentGrants) composed(candidate publication.Candidate, from time.Time, scratch repoport.Scratch) selectionclient.AuthoritySnapshot {
	program := candidate.Program.Joined()
	control := func(kind string, witness codex.Witness) *publication.Control {
		return &publication.Control{
			Kind:             kind,
			Protocol:         program.Protocol,
			BaseSchemaSHA256: witness.BaseSchemaSHA256,
			SchemaSHA256:     witness.SchemaSHA256,
		}
	}
	// Join is for a saved route: it asks for a source that was approved by hand,
	// for a folder that is the workspace itself and for its history.
	composed := &publication.Publication{
		FullShell:                  true,
		Binding:                    candidate.Binding,
		ExecutablePath:             program.Path,
		ExecutableSHA256:           program.SHA256,
		SocketPath:                 candidate.Socket,
		ExpectedCodexHome:          g.Home,
		Protocol:                   program.Protocol,
		SchemaSHA256:               program.Handoff.SchemaSHA256,
		Sandbox:                    publication.AgentSandbox,
		ApprovalPolicy:             publication.AgentApproval,
		GrantedAt:                  from,
		ExpiresAt:                  from.Add(stopWindow),
		HostGeneration:             candidate.HostGeneration,
		ComputerGeneration:         candidate.ComputerGeneration,
		GrantHostGeneration:        candidate.HostGeneration,
		GrantComputerGeneration:    candidate.ComputerGeneration,
		VerifiedComputerGeneration: candidate.ComputerGeneration,
		VerifiedWorkspaceID:        candidate.Binding.WorkspaceID,
		Access:                     string(selectionclient.WorkspaceWrite),
		Measured:                   true,
		Message:                    control(codex.MessageKind, program.Message),
		Interrupt:                  control(codex.InterruptKind, program.Interrupt),
	}
	if program.Followup.Supported() {
		composed.Followup = &publication.Control{
			Kind:             codex.FollowupKind,
			Protocol:         program.Protocol,
			BaseSchemaSHA256: program.Followup.BaseSchemaSHA256,
			SchemaSHA256:     program.Followup.SchemaSHA256,
		}
	}
	return selectionclient.Published(composed).WithRoute(g.HostID, scratch.Path).
		WithScratchIdentity(scratch.Device, scratch.Inode).WithServer(candidate.Server)
}
