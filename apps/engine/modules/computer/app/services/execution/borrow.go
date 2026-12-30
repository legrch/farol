package execution

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Borrow returns the view of s.
func Borrow(s *Service) borrowed { return borrowed{s: s} }

// borrowed presents one Service as the issuer another owner borrows: a service
// may not import this one, so the composition root hands it this view.
type borrowed struct{ s *Service }

var _ capability.IntentIssuer = borrowed{}

// Issue is New behind the issuer port, over the ceiling's two parts.
func Issue(access repo.AccessRepository, tasks peer.CurrentTaskAdmission, clock port.Clock, participant authority.Participant, approval authority.Approval) (capability.IntentIssuer, error) {
	s, err := New(access, tasks, clock, Ceiling{Participant: participant, Approval: approval})
	if err != nil {
		return nil, err
	}
	return Borrow(s), nil
}

// Admit returns no lease interface on refusal.
func (b borrowed) Admit(ctx context.Context, kind authority.Capability) (capability.ExecutionAccessRepository, error) {
	lease, err := b.s.admit(ctx, kind, false)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// AdmitShell lends the same shell lease for correlation and process invocation.
func (b borrowed) AdmitShell(ctx context.Context) (*Lease, error) {
	return b.s.admit(ctx, authority.Shell, false)
}
