package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// PreparedOwnerQuery names the prepared browser route being asked about.
type PreparedOwnerQuery struct{ Binding browser.Binding }

type PreparedOwnerResult struct{ Binding turn.TurnBinding }

// PreparedOwner returns only the exact current reservation's fixed caller
// binding. The browser's DOM identity can never mint TaskEpoch/ParticipantID.
func (s *Service) PreparedOwner(ctx context.Context, query PreparedOwnerQuery) (*PreparedOwnerResult, error) {
	binding := query.Binding
	if s == nil || ctx == nil {
		return nil, domainlifecycle.Invalid
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if err := s.settlementAvailable(ctx); err != nil {
		return nil, err
	}
	h := s.handles[binding.Lease.Identity.OperationID]
	if h == nil {
		return nil, domainlifecycle.Mismatch
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil || h.closed || !view.Bound || browser.BindingOf(view.Binding) != binding {
		return nil, domainlifecycle.Mismatch
	}
	return &PreparedOwnerResult{Binding: h.fixed}, nil
}
