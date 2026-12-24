package preservation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// ObserveQuery selects one observation of a known scope; its digests are zero
// and the observation supplies them.
type ObserveQuery struct {
	Input store.PreservedRecoveryInput
	Visit func(store.PreservedRecoveryInspection) error
}

// ObserveResult reports a completed observation; it went to Visit.
type ObserveResult struct{}

// Observe returns canonical metadata only. A later separately admitted
// preparation must select these exact bytes again; it cannot enable
// discovery. No native claim or mutable handle leaves this read-only visitor.
func (s *Service) Observe(ctx context.Context, q ObserveQuery) (*ObserveResult, error) {
	if err := s.observe(ctx, q.Input, q.Visit); err != nil {
		return nil, err
	}
	return &ObserveResult{}, nil
}

func (s *Service) observe(ctx context.Context, in store.PreservedRecoveryInput, visit func(store.PreservedRecoveryInspection) error) error {
	if visit == nil || in.Selection.HandoffDigest != ([32]byte{}) || in.Selection.LifecycleDigest != ([32]byte{}) || in.Selection.ResultsDigest != ([32]byte{}) {
		return recovery.Refused
	}
	return s.retain(ctx, in, true, func(v store.PreservedRecoveryInspection, _ *claims) error { return visit(v) })
}
