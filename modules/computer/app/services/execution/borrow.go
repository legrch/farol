package execution

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

// Borrowed presents one Service as the issuer another owner borrows: a service
// may not import this one, so the composition root hands it this view.
type Borrowed struct{ s *Service }

var _ port.IntentIssuer = Borrowed{}

// Borrow returns the view of s.
func Borrow(s *Service) Borrowed { return Borrowed{s: s} }

// Issue is New behind the issuer port, over the ceiling's two parts.
func Issue(access port.AccessRepository, tasks port.CurrentTaskAdmission, clock port.Clock, participant authority.Participant, approval authority.Approval) (port.IntentIssuer, error) {
	s, err := New(access, tasks, clock, Ceiling{Participant: participant, Approval: approval})
	if err != nil {
		return nil, err
	}
	return Borrow(s), nil
}

// Admit is Service.Admit. A refusal returns no lease.
func (b Borrowed) Admit(ctx context.Context, kind authority.Capability) (port.ExecutionAccessRepository, error) {
	out, err := b.s.Admit(ctx, AdmitQuery{Kind: kind})
	if err != nil {
		return nil, err
	}
	return out.Lease, nil
}
