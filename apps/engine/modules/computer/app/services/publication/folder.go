package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Folders is the root's publication as the folder commands use it. A launch
// without a root refuses each call.
type Folders struct{ Root *Service }

var _ capability.FolderPublication = Folders{}

func unpublished() *rules.Failure {
	return &rules.Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}
}

// Published answers the receipt of the publication in force at the generation.
func (f Folders) Published(ctx context.Context, generation uint64) (wire.Publication, error) {
	if f.Root == nil {
		return wire.Publication{}, unpublished()
	}
	found, err := f.Root.Published(ctx, PublishedQuery{Generation: generation})
	if err != nil {
		return wire.Publication{}, rules.Unpublished(err)
	}
	return found.Publication, nil
}

// Renew renews the owner approval of the publication.
func (f Folders) Renew(ctx context.Context) error {
	if f.Root == nil {
		return unpublished()
	}
	if _, err := f.Root.Refresh(ctx, RefreshCommand{Attached: true}); err != nil {
		return rules.Unpublished(err)
	}
	return nil
}

// Lease takes the lease of exactly that receipt.
func (f Folders) Lease(ctx context.Context, publication wire.Publication) (capability.CurrentOwnerApproval, error) {
	if f.Root == nil {
		return nil, unpublished()
	}
	leased, err := f.Root.lease(ctx, publication)
	if err != nil {
		return nil, rules.Unpublished(err)
	}
	return leased, nil
}
