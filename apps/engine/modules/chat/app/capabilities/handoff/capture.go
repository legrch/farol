package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// Capture copies only inside the actual owner's callback. Store IO happens after
// WithRetirement has returned, outside that owner's gate. No public receipt-only
// entrypoint exists. The store is a trusted injected authority boundary.
func (s *Capability) Capture(ctx context.Context, binding handoff.Binding, handoffID string, origin repo.CleanRetirement) (*handoff.Publication, error) {
	b, id := binding, handoffID
	if s == nil || s.guard == nil {
		return nil, handoff.Invalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	if origin == nil || !b.Valid() || !opaque.Valid(id) {
		return nil, handoff.Invalid
	}
	var receipt journal.RetirementReceipt
	calls := 0
	err := origin.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
		calls++
		if calls != 1 || r == nil {
			return handoff.Invalid
		}
		receipt = *r
		receipt.Write = journal.CopyRetirement(r.Write)
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return nil, handoff.Refused
	}
	p := handoff.Publication{Binding: b, HandoffID: id, ReceiptDigest: receipt.PublicationDigest}
	r := handoff.Record{Version: 1, Stage: handoff.Captured, Origin: handoff.LiveOwner, Publication: p, Receipt: receipt}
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
