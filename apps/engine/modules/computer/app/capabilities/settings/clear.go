package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Clear answers clearEdit as a neighbour keeps it.
func (s *Capability) Clear(ctx context.Context, operationID string) connector.Recorded {
	return s.clearEdit(ctx, operationID).recorded()
}

// clearEdit acknowledges an undelivered edit of the historical journal: it drops the
// pending record of exactly that operation.
func (s *Capability) clearEdit(ctx context.Context, operationID string) Outcome {
	defer s.enter(context.WithoutCancel(ctx))()
	if s.lost() {
		return s.missed(ctx, settings.ClearEdit, s.refused(codeUnavailable))
	}
	if !s.readable(ctx) {
		return s.refused(codeReadFailed)
	}
	current := s.current()
	switch {
	case current == nil:
		return s.refused(codeUnavailable)
	case !settings.Historical(current, operationID):
		return s.refused(codeNotPending)
	}
	outcome := s.commit(ctx, writing{change: settings.ClearEdit})
	s.release(ctx, operationID)
	return outcome
}
