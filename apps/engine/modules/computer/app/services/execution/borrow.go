package execution

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Borrowed presents one Service as the issuer another owner borrows: a service
// may not import this one, so the composition root hands it this view.
type Borrowed struct{ s *Service }

var _ capability.IntentIssuer = Borrowed{}

// Borrow returns the view of s.
func Borrow(s *Service) Borrowed { return Borrowed{s: s} }

// Issue is New behind the issuer port, over the ceiling's two parts.
func Issue(access repo.AccessRepository, tasks peer.CurrentTaskAdmission, clock port.Clock, participant authority.Participant, approval authority.Approval) (capability.IntentIssuer, error) {
	s, err := New(access, tasks, clock, Ceiling{Participant: participant, Approval: approval})
	if err != nil {
		return nil, err
	}
	return Borrow(s), nil
}

// Admit is Service.Admit. A refusal returns no lease.
func (b Borrowed) Admit(ctx context.Context, kind authority.Capability) (capability.ExecutionAccessRepository, error) {
	out, err := b.s.Admit(ctx, AdmitQuery{Kind: kind})
	if err != nil {
		return nil, err
	}
	return out.Lease, nil
}
