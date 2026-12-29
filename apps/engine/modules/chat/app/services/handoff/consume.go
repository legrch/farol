package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

func (s *Service) Consume(ctx context.Context, cmd ConsumeCommand) (*ConsumeResult, error) {
	p, c := cmd.Publication, cmd.Consumption
	if s == nil || s.guard == nil {
		return nil, Invalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	h, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	r, err := h.Consume(p, c)
	if err != nil {
		return nil, err
	}
	published, err := s.publish(ctx, h, r)
	if err != nil {
		return nil, err
	}
	return &ConsumeResult{Scope: c.Next, Proof: &retainedOrigin{receipt: domainhandoff.CopyRecord(r).Receipt, guard: s.guard}, History: &HistoryOrigin{owner: s, anchor: repo.HistoryAnchor{HeadDigest: published.Digest, Consumption: c}}}, nil
}

type retainedOrigin struct {
	guard   domainowner.Gate
	receipt journal.RetirementReceipt
	used    bool
}

func (p *retainedOrigin) WithRetirement(ctx context.Context, inspect func(*journal.RetirementReceipt) error) error {
	if p == nil || ctx == nil || inspect == nil {
		return Invalid
	}
	p.guard.Lock()
	defer p.guard.Unlock()
	if p.used {
		return Refused
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	// Even a failed constructor/callback consumes this in-memory one-shot proof.
	p.used = true
	r := p.receipt
	r.Write = journal.CopyRetirement(r.Write)
	if err := inspect(&r); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	return nil
}

var _ repo.CleanRetirement = (*retainedOrigin)(nil)
