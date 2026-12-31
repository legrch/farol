package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
)

type retirementProof struct {
	owner   *Capability
	receipt journal.RetirementReceipt
}

var _ repo.CleanRetirement = (*retirementProof)(nil)

func (p *retirementProof) WithRetirement(ctx context.Context, inspect func(*journal.RetirementReceipt) error) error {
	if p == nil || p.owner == nil || ctx == nil || inspect == nil {
		return lifecycle.Invalid
	}
	s := p.owner
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return lifecycle.Cancelled
	}
	if s.retired != p || s.unknown || s.retiring || s.pending != nil {
		return lifecycle.Unsettled
	}
	copy := p.receipt
	copy.Write = journal.CopyRetirement(copy.Write)
	if err := inspect(&copy); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return lifecycle.Cancelled
	}
	return nil
}
