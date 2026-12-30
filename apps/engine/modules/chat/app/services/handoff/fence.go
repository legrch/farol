package handoff

import (
	"context"
)

func (s *Service) markUnknown(ctx context.Context) {
	if !s.uncertain {
		s.uncertain = true
		// Cancellation after possible publication cannot suppress its uncertainty
		// fence. This is a distinct one-shot fence, never a publication retry.
		_ = s.store.Fence(context.WithoutCancel(ctx))
	}
}
