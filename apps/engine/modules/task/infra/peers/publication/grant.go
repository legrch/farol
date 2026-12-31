package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

// Grants reads what the live publication of one host gives the handoff. No grant
// comes from an earlier read: every call visits the publication again.
type Grants struct {
	Publication Client
	HostID      string
	// Scratch opens the private directory the clients of the lifetime work in.
	// It answers the same one on every call.
	Scratch func(context.Context) (repo.Scratch, error)
	// Verifier makes the check of one sealed authority.
	Verifier func() codexclient.SelectionVerifier
	Now      func() time.Time
	// See, Create and Control select the methods of this run. The slot separately
	// checks the live participant for the selected workspace.
	See, Create, Control bool
	// Retained remembers what was read for the owner's stop. Nil remembers nothing.
	Retained *Retained
}

var _ capability.HandoffGrants = Grants{}

// Current is the grant of the publication as it is now. Without the right to
// see, without a current route, and for an approval policy that lets a turn run
// without asking anybody, there is none.
func (g Grants) Current(ctx context.Context) (*capability.HandoffGrant, error) {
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
	read := func(ctx context.Context) (codexclient.AuthoritySnapshot, error) {
		snapshot, err := g.Publication.Current(ctx, g.HostID, root.Path)
		if err != nil {
			return codexclient.AuthoritySnapshot{}, err
		}
		if g.Publication.Origin() != origin {
			return codexclient.AuthoritySnapshot{}, domain.ErrIdentity
		}
		// Codex's server is replaced while Farol runs, so every read asks which one
		// listens now.
		return snapshot.WithScratchIdentity(root.Device, root.Inode).WithServer(codexclient.ServerOf(snapshot.Selection.SocketPath)), nil
	}
	snapshot, err := read(ctx)
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	selected := snapshot.Selection
	if selected.ApprovalPolicy != "untrusted" && selected.ApprovalPolicy != "on-request" {
		return nil, domain.ErrUnavailable
	}
	authority, err := codexclient.NewSelectionAuthority(codexclient.SelectionAuthorityOptions{Selected: snapshot, ReadCurrent: read, Verifier: g.Verifier(), Now: g.Now})
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	if snapshot.State == codexclient.AuthorityJournal {
		return &capability.HandoffGrant{
			ComputerGeneration: snapshot.ComputerGeneration, Origin: origin, Selection: snapshot.Profile(), Authority: authority, RecheckJournal: authority.RecheckJournal,
			Sandbox: selected.Sandbox, ApprovalPolicy: selected.ApprovalPolicy, ExpiresAt: selected.ExpiresAt, See: true,
		}, nil
	}
	g.Retained.retain(snapshot, saved, g.Now())
	actions := proven(snapshot)
	if g.Create && !g.Control {
		actions = task.Capabilities{Create: actions.Create}
	}
	return &capability.HandoffGrant{
		ComputerGeneration: snapshot.ComputerGeneration, Origin: origin, Selection: snapshot.Profile(), Authority: authority, RecheckJournal: authority.RecheckJournal,
		Sandbox: selected.Sandbox, ApprovalPolicy: selected.ApprovalPolicy, ExpiresAt: selected.ExpiresAt,
		See: g.See, Control: g.Control || g.Create && actions.Create, Capabilities: actions,
	}, nil
}

// proven is what a handed off task can be asked under this read. Steering is
// covered by what the grant already requires.
func proven(s codexclient.AuthoritySnapshot) task.Capabilities {
	stop := s.Interrupt != codexclient.InterruptQualification{}
	if !s.Selection.FullShell {
		return task.Capabilities{Cancel: stop}
	}
	actions := task.Proven(s.Message != codexclient.MessageQualification{}, s.Followup != codexclient.FollowupQualification{}, stop)
	actions.Message = true
	return actions
}
