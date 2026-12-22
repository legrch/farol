package boot

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	browsesvc "github.com/legrch/farol/modules/computer/app/services/browse"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	browsect "github.com/legrch/farol/modules/computer/contracts/browse"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
)

type ownerApprovalStore interface {
	WithOwnerApproval(context.Context, func(accessrepo.Status, *authority.Approval) error) error
}

// settingsAuthority takes the Settings lease of the requested publication. It
// needs a native workspace and a Store with the owner approval read.
func (s *ComputerIngress) settingsAuthority(ctx context.Context, requested wire.ComputerAuthorityPublication) (*publication.Lease, error) {
	if _, ok := s.store.(ownerApprovalStore); !ok || s.native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	out, err := s.root.Lease(ctx, publication.LeaseQuery{Publication: connectordesktop.PublicationFromWire(requested)})
	if err != nil {
		return nil, err
	}
	return out.Lease, nil
}

// settingsContract is the browsing contract under the requested publication.
func (s *ComputerIngress) settingsContract(ctx context.Context, requested wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
	current, err := s.settingsAuthority(ctx, requested)
	if err != nil {
		return nil, err
	}
	return browsect.New(browsesvc.New(current, s.native, s.publicationClock())), nil
}

// settingsReads is the desktop route of the four owner Settings reads.
func (s *ComputerIngress) settingsReads() settingsdesktop.Browse {
	return settingsdesktop.Browse{Ready: s.native != nil, Refresh: s.refreshCurrentApproval, Select: s.settingsContract}
}
