package preservation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// InspectQuery selects one read-only inspection of the selected digests.
// Visit runs inside every held claim, between two complete rechecks.
type InspectQuery struct {
	Input store.PreservedRecoveryInput
	Visit func(store.PreservedRecoveryInspection) error
}

// InspectResult reports a completed inspection; the observation went to Visit.
type InspectResult struct{}

// Inspect observes the exact selected digests under every held claim. It has
// no command; it keeps the observation the native tests compare.
func (s *Service) Inspect(ctx context.Context, q InspectQuery) (*InspectResult, error) {
	if q.Visit == nil {
		return nil, recovery.Refused
	}
	if err := s.retain(ctx, q.Input, false, func(v store.PreservedRecoveryInspection, _ *claims) error { return q.Visit(v) }); err != nil {
		return nil, err
	}
	return &InspectResult{}, nil
}
