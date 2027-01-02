package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// Publications holds the publication fence while a slot checks its authority.
type Publications interface {
	Unavailable() error
	WithCurrent(context.Context, func(publication.Current) error) error
}

// DocumentPublication is the root's publication as the approval of the saved
// settings uses it.
type DocumentPublication interface {
	// Withdraw withdraws the fence in memory alone.
	Withdraw() (uint64, error)
	// DeactivateAfterAdmission withdraws under the operation once the admission
	// under way has ended or has taken too long, and answers the new fence
	// revision and the Store revision.
	DeactivateAfterAdmission(ctx context.Context, operation string) (fence, revision uint64, err error)
	// Amend replaces what the publication carries, and reports whether it did.
	Amend(ctx context.Context, publication identity.Publication, choose func(context.Context, authority.Approval) (any, error)) (bool, error)
	// Publish publishes what prepare returns, under the operation.
	Publish(ctx context.Context, operation string, prepare func(context.Context) (*publication.Prepared, error)) (identity.Publication, error)
	// Identity is the identity the root was built for.
	Identity() authority.PublicationIdentity
}
