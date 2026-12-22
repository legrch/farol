package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
)

// publicationClock is the root's clock, or the Store's when none was
// selected.
func (s *ComputerIngress) publicationClock() port.Clock {
	if s.clock == nil {
		return accessrepo.Clock{}
	}
	return s.clock
}

// refreshCurrentApproval refreshes the attached renewal, or the owner's own
// publication when none is attached.
func (s *ComputerIngress) refreshCurrentApproval(ctx context.Context) error {
	_, err := s.root.Refresh(ctx, publication.RefreshCommand{Attached: true})
	return err
}

// refreshApproval is one renewal attempt for scope (see publication.Refresh).
func (s *ComputerIngress) refreshApproval(ctx context.Context, scope *publication.Renewal) error {
	_, err := s.root.Refresh(ctx, publication.RefreshCommand{Renewal: scope})
	return err
}
