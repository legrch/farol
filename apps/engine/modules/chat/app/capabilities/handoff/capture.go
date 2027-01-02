package handoff

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// Capture copies only inside the actual owner's callback. Store IO happens after
// WithRetirement has returned, outside that owner's gate. No public receipt-only
// entrypoint exists. The store is a trusted injected authority boundary.
func (s *Capability) Capture(ctx context.Context, params capabilityport.CaptureHandoffParams) (*handoff.Publication, error) {
	b, id := params.Binding, params.HandoffID
	if s == nil || s.guard == nil {
		return nil, domain.ErrHandoffInvalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	if params.Origin == nil || !b.Valid() || !opaque.Valid(id) {
		return nil, domain.ErrHandoffInvalid
	}
	var receipt journal.RetirementReceipt
	calls := 0
	err := params.Origin.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
		calls++
		if calls != 1 || r == nil {
			return domain.ErrHandoffInvalid
		}
		receipt = *r
		receipt.Write = journal.CopyRetirement(r.Write)
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return nil, domain.ErrHandoffRefused
	}
	p := handoff.Publication{
		Binding:       b,
		HandoffID:     id,
		ReceiptDigest: receipt.PublicationDigest,
	}
	r := handoff.Record{
		Version:     1,
		Stage:       handoff.Captured,
		Origin:      handoff.LiveOwner,
		Publication: p,
		Receipt:     receipt,
	}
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
