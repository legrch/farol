package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// Capture copies only inside the actual owner's callback. Store IO happens after
// WithRetirement has returned, outside that owner's gate. No public receipt-only
// entrypoint exists. The store is a trusted injected authority boundary.
func (s *Capability) Capture(ctx context.Context, binding domainhandoff.Binding, handoffID string, origin repo.CleanRetirement) (*domainhandoff.Publication, error) {
	b, id := binding, handoffID
	if s == nil || s.guard == nil {
		return nil, domainhandoff.Invalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	if origin == nil || !b.Valid() || !opaque.Valid(id) {
		return nil, domainhandoff.Invalid
	}
	var receipt journal.RetirementReceipt
	calls := 0
	err := origin.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
		calls++
		if calls != 1 || r == nil {
			return domainhandoff.Invalid
		}
		receipt = *r
		receipt.Write = journal.CopyRetirement(r.Write)
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return nil, domainhandoff.Refused
	}
	p := domainhandoff.Publication{Binding: b, HandoffID: id, ReceiptDigest: receipt.PublicationDigest}
	r := domainhandoff.Record{Version: 1, Stage: domainhandoff.Captured, Origin: domainhandoff.LiveOwner, Publication: p, Receipt: receipt}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	h, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = s.publish(ctx, h, r); err != nil {
		return nil, err
	}
	return &p, nil
}
