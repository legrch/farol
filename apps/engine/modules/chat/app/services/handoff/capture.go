package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// CaptureCommand names one publication of the actual origin's retirement.
type CaptureCommand struct {
	Binding   domainhandoff.Binding
	HandoffID string
}

type CaptureResult struct{ Publication domainhandoff.Publication }

// Capture copies only inside the actual owner's callback. Store IO happens after
// WithRetirement has returned, outside that owner's gate. No public receipt-only
// entrypoint exists. The store is a trusted injected authority boundary.
func (publisher publisher) Capture(ctx context.Context, cmd CaptureCommand) (*CaptureResult, error) {
	s, origin := publisher.service, publisher.origin
	b, id := cmd.Binding, cmd.HandoffID
	if s == nil || s.guard == nil {
		return nil, Invalid
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	if origin == nil || !b.Valid() || !opaque.Valid(id) {
		return nil, Invalid
	}
	var receipt journal.RetirementReceipt
	calls := 0
	err := origin.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
		calls++
		if calls != 1 || r == nil {
			return Invalid
		}
		receipt = *r
		receipt.Write = journal.CopyRetirement(r.Write)
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return nil, Refused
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
	return &CaptureResult{Publication: p}, nil
}

// publisher binds the exact retirement supplied by the retiring owner.
type publisher struct {
	service *Service
	origin  repo.CleanRetirement
}

func publisherFrom(s *Service, origin repo.CleanRetirement) publisher {
	return publisher{s, origin}
}
