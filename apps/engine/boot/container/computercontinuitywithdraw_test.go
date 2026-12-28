package container

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
)

// Test-only synthetic Go access owner. No live native process or Mac setup.
type continuityReadFixture struct {
	accessrepo.Held
	original string
	planned  journal.Receipt
	checks   int
	statuses int
}

func (f *continuityReadFixture) TransitionEffectSnapshot(_ context.Context, id string, phase journal.Phase, receipt journal.Receipt) (accessrepo.Status, error) {
	f.checks++
	if id != f.original || phase != journal.WithdrawIntent || receipt != f.planned {
		return accessrepo.Status{}, workspacect.StoreUnavailable()
	}
	return accessrepo.Status{Revision: 5, Generation: 3, ApprovalPresent: true}, nil
}

func (f *continuityReadFixture) Status(context.Context) (accessrepo.Status, error) {
	f.statuses++
	return accessrepo.Status{}, workspacect.StoreUnavailable() // ordinary WAL-fenced read
}

// withdrawForContinuity is the root's native withdrawal as the trusted
// continuity owner reaches it; no desktop method is registered.
func (s *ComputerIngress) withdrawForContinuity(ctx context.Context, original string, planned journal.Receipt) (journal.Receipt, error) {
	out, err := s.root.WithdrawForContinuity(ctx, publication.WithdrawForContinuityCommand{Original: original, Planned: planned})
	if err != nil {
		return journal.Receipt{}, err
	}
	return out.Receipt, nil
}
