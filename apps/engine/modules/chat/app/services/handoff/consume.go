package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// successor holds one shared, single-use proof for the exact consumed scope.
// Copies must share the same spent flag, even when the journal constructor fails.
type successor struct {
	*retainedOrigin
	scope   journal.Scope
	History *HistoryOrigin
}

// Succeed hands the journal the original proof and its paired scope.
// The journal consumes the proof under the handoff guard after publication.
func (s *successor) Succeed(ctx context.Context, opening repo.JournalOpening) error {
	return opening.Succeed(ctx, s.scope, s.retainedOrigin)
}

// Scope identifies the only generation admitted by this consumption.
func (s *successor) Scope() journal.Scope { return s.scope }

// consume durably claims the terminated publication for one successor.
func consume(ctx context.Context, s *Service, p domainhandoff.Publication, c domainhandoff.Consumption) (*successor, error) {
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
	return &successor{
		retainedOrigin: &retainedOrigin{receipt: domainhandoff.CopyRecord(r).Receipt, guard: s.guard},
		scope:          c.Next,
		History:        &HistoryOrigin{owner: s, anchor: repo.HistoryAnchor{HeadDigest: published.Digest, Consumption: c}},
	}, nil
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
		return domainhandoff.Cancelled
	}
	// Even a failed constructor/callback consumes this in-memory one-shot proof.
	p.used = true
	r := p.receipt
	r.Write = journal.CopyRetirement(r.Write)
	if err := inspect(&r); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return domainhandoff.Cancelled
	}
	return nil
}

var _ repo.CleanRetirement = (*retainedOrigin)(nil)
