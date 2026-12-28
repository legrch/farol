package publication

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Folders is the root's publication as the folder commands use it. A launch
// without a root refuses each call.
type Folders struct{ Root *Service }

var _ capability.FolderPublication = Folders{}

// refused is a failure of the publication owner in the folder commands' form.
// Only its Refusal proves that nothing happened; anything else stays as it is,
// which leaves the read or the edit unknown.
func refused(err error) error {
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		return err
	}
	var classified *authority.Failure
	if errors.As(err, &classified) {
		return &rules.Failure{Code: classified.Code}
	}
	return unpublished()
}

func unpublished() *rules.Failure {
	return &rules.Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}
}

// Published answers the receipt of the publication in force at the generation.
func (f Folders) Published(ctx context.Context, generation uint64) (connector.Publication, error) {
	if f.Root == nil {
		return connector.Publication{}, unpublished()
	}
	found, err := f.Root.Published(ctx, PublishedQuery{Generation: generation})
	if err != nil {
		return connector.Publication{}, refused(err)
	}
	return found.Publication, nil
}

// Renew renews the owner approval of the publication.
func (f Folders) Renew(ctx context.Context) error {
	if f.Root == nil {
		return unpublished()
	}
	if _, err := f.Root.Refresh(ctx, RefreshCommand{Attached: true}); err != nil {
		return refused(err)
	}
	return nil
}

// Lease takes the lease of exactly that receipt.
func (f Folders) Lease(ctx context.Context, publication connector.Publication) (capability.CurrentOwnerApproval, error) {
	if f.Root == nil {
		return nil, unpublished()
	}
	leased, err := f.Root.Lease(ctx, LeaseQuery{Publication: publication})
	if err != nil {
		return nil, refused(err)
	}
	return leased.Lease, nil
}
