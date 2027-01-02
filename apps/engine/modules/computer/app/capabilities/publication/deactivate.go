package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Deactivate withdraws the fence without waiting for the effects gate.
// Status still reports a pending Stop to Settings before a save.
func (s *Capability) Deactivate(ctx context.Context, operation string) (uint64, error) {
	if ctx == nil || ctx.Err() != nil {
		return 0, workspace.Unavailable()
	}
	if err := s.claims.Consume(operation); err != nil {
		return 0, err
	}
	fence, err := s.withdraw()
	if err != nil {
		return 0, err
	}
	_, err = s.store.ReadApprovalStatus(ctx)
	if err != nil {
		return 0, err
	}
	return fence, nil
}
