package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// ConcludedQuery asks what the recovery concluded of the fence.
type ConcludedQuery struct{}

// ConcludedResult has no Fence while nothing is concluded.
type ConcludedResult struct{ Fence *session.Fence }

// Concluded answers without waiting for a recovery under way.
func (r *Service) Concluded(context.Context, ConcludedQuery) (*ConcludedResult, error) {
	if r == nil {
		return &ConcludedResult{}, nil
	}
	select {
	case <-r.concluded:
		fence := r.fence
		return &ConcludedResult{Fence: &fence}, nil
	default:
		return &ConcludedResult{}, nil
	}
}
