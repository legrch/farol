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

// ClaudeProjection is what the writer of the settings tells the publisher of what
// a local Claude may do. The writer calls Pause and Refresh inside its turn.
type ClaudeProjection interface {
	// Pause withdraws the projection that candidate would change.
	Pause(ctx context.Context, candidate *document.Object)
	// Refresh publishes the projection of the adopted document, nil where none is.
	Refresh(ctx context.Context, held *document.Object)
	// Retire withdraws the projection for good. It needs no turn.
	Retire()
}

// ClaudeChanges tells of the next change of that projection or of the saved
// choice behind it. A reader takes Changed before it reads the choice.
type ClaudeChanges interface {
	Changed() <-chan struct{}
}

// LocalSettings is the saved choice.
type LocalSettings interface {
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
