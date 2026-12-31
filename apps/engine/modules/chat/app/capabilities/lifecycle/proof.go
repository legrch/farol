package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
)

type retirementProof struct {
	owner   *Capability
	receipt domainjournal.RetirementReceipt
}

var _ repo.CleanRetirement = (*retirementProof)(nil)

func (p *retirementProof) WithRetirement(ctx context.Context, inspect func(*domainjournal.RetirementReceipt) error) error {
	if p == nil || p.owner == nil || ctx == nil || inspect == nil {
		return domainlifecycle.Invalid
	}
	s := p.owner
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return domainlifecycle.Cancelled
	}
	if s.retired != p || s.unknown || s.retiring || s.pending != nil {
		return domainlifecycle.Unsettled
	}
	copy := p.receipt
	copy.Write = domainjournal.CopyRetirement(copy.Write)
	if err := inspect(&copy); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return domainlifecycle.Cancelled
	}
	return nil
}
