package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// Current is the grant of the publication as it is now. Without the right to
// see, without a current route, and for an approval policy that lets a turn run
// without asking anybody, there is none.
func (g Grants) Current(ctx context.Context) (*capabilityport.HandoffGrant, error) {
	if !g.See || g.Scratch == nil || g.Verifier == nil || g.Now == nil {
		return nil, domain.ErrUnavailable
	}
	root, err := g.Scratch(ctx)
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	origin := g.Publication.Origin()
	if origin == (codex.ProfileOrigin{}) {
		return nil, domain.ErrUnavailable
	}
	read := func(ctx context.Context) (selectionclient.AuthoritySnapshot, error) {
		snapshot, err := g.Publication.Current(ctx, g.HostID, root.Path)
		if err != nil {
			return selectionclient.AuthoritySnapshot{}, err
		}
		if g.Publication.Origin() != origin {
			return selectionclient.AuthoritySnapshot{}, domain.ErrIdentity
		}
		// Codex's server is replaced while Farol runs, so every read asks which one
		// listens now.
		return snapshot.WithScratchIdentity(root.Device, root.Inode).WithServer(boundaryclient.ServerOf(snapshot.Selection.SocketPath)), nil
	}
	snapshot, err := read(ctx)
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	selected := snapshot.Selection
	if selected.ApprovalPolicy != "untrusted" && selected.ApprovalPolicy != "on-request" {
		return nil, domain.ErrUnavailable
	}
	authority, err := selectionclient.NewSelectionAuthority(selectionclient.SelectionAuthorityOptions{
		Selected:    snapshot,
		ReadCurrent: read,
		Verifier:    g.Verifier(),
		Now:         g.Now,
	})
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	if snapshot.State == selectionclient.AuthorityJournal {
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
		}, nil
	}
	g.Retained.retain(snapshot, saved, g.Now())
	actions := proven(snapshot)
	if g.Create && !g.Control {
		actions = task.Capabilities{Create: actions.Create}
	}
	return &capabilityport.HandoffGrant{
		ComputerGeneration: snapshot.ComputerGeneration,
		Origin:             origin,
		Selection:          selectionclient.Profile(snapshot),
		Authority:          authority,
		RecheckJournal:     authority.RecheckJournal,
		Sandbox:            selected.Sandbox,
		ApprovalPolicy:     selected.ApprovalPolicy,
		ExpiresAt:          selected.ExpiresAt,
		See:                g.See,
		Control:            g.Control || g.Create && actions.Create,
		Capabilities:       actions,
	}, nil
}
