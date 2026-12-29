package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

// ObserveOwnerStoppedHealthQuery names the runtime the retired owner was
// launched over.
type ObserveOwnerStoppedHealthQuery struct{ ExpectedInstanceID string }

// ObserveOwnerStoppedHealthResult is the stopped presentation of that owner.
type ObserveOwnerStoppedHealthResult ObserveHealthResult

// ObserveOwnerStoppedHealth reads only the original retired owner. Current
// consent, lifecycle cause and operation settlement are additionally fenced by
// root. This read has no journal IO and never enters positive WithCurrent.
func (s *Service) ObserveOwnerStoppedHealth(ctx context.Context, query ObserveOwnerStoppedHealthQuery) (*ObserveOwnerStoppedHealthResult, error) {
	if s == nil || ctx == nil || s.clock == nil || ctx.Err() != nil {
		return nil, failure()
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	if ctx.Err() != nil || s.phase != withdrawn || !s.withdrawalConfirmed || !s.ownerStopConfirmed || query.ExpectedInstanceID != s.launch.Host.RuntimeID {
		return nil, failure()
	}
	now := s.clock.Now().UnixMilli()
	if ctx.Err() != nil || now <= 0 {
		return nil, failure()
	}
	observed := connection.ObserveOwnerStopped(uint64(now))
	if observed.State != connection.StateStopped {
		return nil, failure()
	}
	return &ObserveOwnerStoppedHealthResult{
		State: string(observed.State), Reason: string(observed.Reason),
		ObservedAtMillis: healthCopyMillis(observed.ObservedAtMillis),
		ValidUntilMillis: healthCopyMillis(observed.ValidUntilMillis),
	}, nil
}
