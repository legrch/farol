package capability

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// OwnerApprovals serializes a change of the local grant with every protected
// approval read. The callback runs synchronously under the Store gate.
type OwnerApprovals interface {
	WithOwnerApproval(context.Context, func(repoport.ApprovalStatus, *authority.Approval) error) error
}

// ApprovalProjection narrows the current computer approval for one client.
// Project runs under the Store lock. It must be pure, quick and take no lock.
// Nil withholds the approval for this read.
type ApprovalProjection interface {
	Project(authority.Approval) *authority.Approval
}

// Acknowledged answers the publication of one Computer generation that this
// run has confirmed, or refuses.
type Acknowledged interface {
	// Changed closes at the next change of receipt or availability.
	Changed() <-chan struct{}
	Acknowledged(ctx context.Context, generation uint64) (identity.Publication, error)
}

// LocalSettings is the saved choice. Changed is closed at the next change, so a
// reader takes it before it reads Current.
type LocalSettings interface {
	Changed() <-chan struct{}
	Current(context.Context) *document.Object
}

// LocalCommands is the command ledger shared by the two connector owners.
type LocalCommands interface {
	Admit(identity.Client) error
	Withdraw(context.Context, identity.Client) error
}

// LocalEntry proves a private launch without joining the session.
type LocalEntry interface {
	Load(string) (clientport.MemberLaunch, error)
}
