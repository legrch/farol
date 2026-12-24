package folder

import (
	"context"
	"errors"
	"fmt"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	browsect "github.com/legrch/farol/apps/engine/modules/computer/contracts/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Published is the root's publication as the folder commands use it: Open is
// Browse.Open and Publication is Edits.Publication.
type Published struct {
	Root   *publicationsvc.Service
	Native store.Workspace
	Clock  func() port.Clock
}

// refused is a failure of the publication owner in the browsing contract's
// form. Only its Refusal proves that nothing happened; anything else stays as
// it is, which leaves the read or the edit unknown.
func refused(err error) error {
	var refusal *publicationsvc.Refusal
	if !errors.As(err, &refusal) {
		return err
	}
	var classified *authority.Failure
	if errors.As(err, &classified) {
		return &browsect.Failure{Code: classified.Code, Source: string(classified.Source), Retry: "never"}
	}
	return unpublished()
}

func unpublished() *browsect.Failure {
	return &browsect.Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Source: "authority-store", Retry: "never"}
}

// look reads the publication in force at the generation.
func (p Published) look(ctx context.Context, generation uint64) (connector.Publication, error) {
	if p.Root == nil {
		return connector.Publication{}, &publicationsvc.Refusal{Cause: unpublished()}
	}
	found, err := p.Root.Published(ctx, publicationsvc.PublishedQuery{Generation: generation})
	if err != nil {
		return connector.Publication{}, err
	}
	return found.Publication, nil
}

// Publication answers the receipt an edit is dispatched under. The mutation
// owner renews the approval and takes the lease of this receipt itself, so a
// withdrawal after the look is refused there. A refusal here is before anything
// is saved or sent.
func (p Published) Publication(ctx context.Context, generation uint64) (connector.Publication, error) {
	found, err := p.look(ctx, generation)
	var refusal *publicationsvc.Refusal
	if errors.As(err, &refusal) {
		err = fmt.Errorf("%w: %w", capability.EditUnsent, err)
	}
	return found, err
}

// Open renews the owner approval and gives the browsing contract of the
// publication in force at the generation. The contract's lease is of that one
// receipt, so it reads nothing once the publication is withdrawn or replaced.
func (p Published) Open(ctx context.Context, generation uint64) (*browsect.Contract, error) {
	if p.Native == nil || p.Clock == nil {
		return nil, unpublished()
	}
	// The look comes first: no renewal is spent on a generation nobody
	// published.
	found, err := p.look(ctx, generation)
	if err != nil {
		return nil, refused(err)
	}
	if _, err = p.Root.Refresh(ctx, publicationsvc.RefreshCommand{Attached: true}); err != nil {
		return nil, refused(err)
	}
	leased, err := p.Root.Lease(ctx, publicationsvc.LeaseQuery{Publication: found})
	if err != nil {
		return nil, refused(err)
	}
	return browsect.New(browsesvc.New(leased.Lease, p.Native, p.Clock())), nil
}
