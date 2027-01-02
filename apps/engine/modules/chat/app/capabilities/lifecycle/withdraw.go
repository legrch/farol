package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Withdraw closes only the actual bare, never-dispatched admission.
// Known cancellation and the explicit business ACK use the same owning journal.
// A successful exact duplicate only observes terminal state. Pending/unknown
// writes cannot authorize a cancellation or acknowledgement retry.
func (h *handle) Withdraw(ctx context.Context) error {
	if h == nil || h.owner == nil || ctx == nil {
		return domain.ErrLifecycleInvalid
	}
	s := h.owner
	s.deps.Gate.Lock()
	if s.handles[h.fixed.OperationID] != h {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleMismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	before, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil || h.conversation != nil || h.staged != nil || h.observing {
		s.deps.Gate.Unlock()
		return domain.ErrTurnTransition
	}
	if h.readWithdrawal {
		known := h.closed && before.Phase == turn.Cancelled && before.HasResult && before.Result == (turn.Result{
			ID:      h.fixed.OperationID,
			Outcome: turn.CancelledOutcome,
			Code:    "NOT_DISPATCHED",
		}) && before.DeliveryAcknowledged && before.LifecycleSettled && !before.Reserved && h.ackRevision != 0
		s.deps.Gate.Unlock()
		if known {
			return nil
		}
		return domain.ErrLifecycleUnsettled
	}
	if h.closed || !before.Bare() {
		s.deps.Gate.Unlock()
		return domain.ErrTurnTransition
	}
	candidate := s.queue.Clone()
	after, err := candidate.Cancel(h.fixed.Identity(), h.fixed.OperationID)
	if err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	h.closed, h.readWithdrawal = true, true
	m := s.begin(candidate, h, repoport.JournalEntry{
		Binding: h.fixed,
		Kind:    journal.Cancel,
		Before:  before,
		After:   after,
		Closed:  true,
	})
	m.readWithdrawal = true
	s.deps.Gate.Unlock()
	if err := s.commit(ctx, m, true); err != nil {
		return err
	}
	// The known cancel commit stages this same writer's ACK before releasing
	// Gate. Keep journal IO outside Gate without allowing another writer between.
	return s.commit(ctx, m, true)
}

// stageReadWithdrawalACK runs under the known cancel publication's Gate. Reuse
// the exact pending mutation/fence, as with browser effect settlement; unknown
// cancellation never reaches this continuation and unknown ACK never retries.
func (s *Capability) stageReadWithdrawalACK(m *mutation) error {
	candidate := s.queue.Clone()
	after, err := candidate.Acknowledge(m.handle.fixed.Identity(), m.entry.After.Result.ID)
	if err != nil {
		s.unknown = true
		return domain.ErrLifecycleUnsettled
	}
	m.candidate = candidate
	m.entry = repoport.JournalEntry{
		Binding: m.handle.fixed,
		Kind:    journal.Acknowledge,
		Before:  m.entry.After,
		After:   after,
		Closed:  true,
	}
	return nil
}
