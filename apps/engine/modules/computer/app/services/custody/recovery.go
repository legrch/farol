package custody

import (
	"context"
)

// RecoveryQuery asks what can still be settled.
type RecoveryQuery struct{}

// RecoveryResult is nil where nothing can.
type RecoveryResult struct{ Recovery *Recovery }

// Recovery answers without waiting for a command under way.
func (s *Service) Recovery(ctx context.Context, _ RecoveryQuery) (*RecoveryResult, error) {
	return &RecoveryResult{Recovery: s.owned(ctx).recovery()}, nil
}
