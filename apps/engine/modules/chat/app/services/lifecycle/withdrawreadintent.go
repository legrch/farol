package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// WithdrawReadIntentCommand names the bare admission to withdraw.
type WithdrawReadIntentCommand struct{ Admission *Handle }

type WithdrawReadIntentResult struct{}

// WithdrawReadIntent closes only the actual bare, never-dispatched admission.
// Known cancellation and the explicit business ACK use the same owning journal.
// A successful exact duplicate only observes terminal state. Pending/unknown
// writes cannot authorize a cancellation or acknowledgement retry.
func (s *Service) WithdrawReadIntent(ctx context.Context, cmd WithdrawReadIntentCommand) (*WithdrawReadIntentResult, error) {
	if err := s.withdrawReadIntent(ctx, cmd.Admission); err != nil {
		return nil, err
	}
	return &WithdrawReadIntentResult{}, nil
}

func (s *Service) withdrawReadIntent(ctx context.Context, h *Handle) error {
	if s == nil || ctx == nil || h == nil || h.owner != s {
		return Invalid
	}
	s.deps.Gate.Lock()
	if s.handles[h.fixed.OperationID] != h {
		s.deps.Gate.Unlock()
		return Mismatch
	}
	if err := s.settlementAvailable(ctx); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	before, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil || h.conversation != nil || h.staged != nil || h.observing || h.unresolvedCallID != "" {
		s.deps.Gate.Unlock()
		return turn.Transition
	}
	if h.readWithdrawal {
		known := h.closed && before.Phase == turn.Cancelled && before.HasResult && before.Result == (turn.Result{ID: h.fixed.OperationID, Outcome: turn.CancelledOutcome, Code: "NOT_DISPATCHED"}) && before.DeliveryAcknowledged && before.LifecycleSettled && !before.Reserved && h.ackRevision != 0
		s.deps.Gate.Unlock()
		if known {
			return nil
		}
		return Unsettled
	}
	if h.closed || !bareReadAdmission(before) {
		s.deps.Gate.Unlock()
		return turn.Transition
	}
	candidate := s.queue.Clone()
	after, err := candidate.Cancel(identity(h.fixed), h.fixed.OperationID)
	if err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	h.closed, h.readWithdrawal = true, true
	m := s.begin(candidate, h, repo.JournalEntry{Binding: h.fixed, Kind: "cancel", Before: before, After: after, Closed: true})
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
func (s *Service) stageReadWithdrawalACK(m *mutation) error {
	candidate := s.queue.Clone()
	after, err := candidate.Acknowledge(identity(m.handle.fixed), m.entry.After.Result.ID)
	if err != nil {
		s.unknown = true
		return Unsettled
	}
	m.candidate = candidate
	m.entry = repo.JournalEntry{Binding: m.handle.fixed, Kind: "acknowledge", Before: m.entry.After, After: after, Closed: true}
	return nil
}

func bareReadAdmission(view turn.Snapshot) bool {
	return view.Phase == turn.Admitted && !view.Reserved && !view.Bound && !view.SendIntent && !view.HasResult && view.OutstandingCallID == ""
}
