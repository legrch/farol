package turn

import "github.com/legrch/farol/apps/engine/modules/chat/domain"

// QuiescenceEvidence is mapped only from a validated Desktop Quiescent event.
// The application correlates that event to the exact retained result; a result,
// hidden view, disconnect or cancellation intent alone is not this evidence.
type QuiescenceEvidence struct {
	Binding   Binding
	ResultID  string
	Sequence  uint64
	Confirmed bool
}

// DisposalEvidence is a confirmation that the page let go of the view of the
// exact reservation. It covers cleanup when Prepare never bound a document.
// No program makes that step now; stored journals and retirements hold the value.
type DisposalEvidence struct {
	Reservation Reservation
	ResultID    string
	Confirmed   bool
}

// Settle requires affirmative, correlated quiescence after the latest delta.
// Unknown outcomes cannot be reconciled by ordinary cleanup observations.
func (t Turn) Settle(evidence QuiescenceEvidence) (Turn, error) {
	if !t.matches(evidence.Binding) {
		return t, domain.ErrTurnCorrelation
	}
	if !t.hasResult || t.result.Outcome == UnknownOutcome {
		return t, domain.ErrTurnUnsettled
	}
	if evidence.ResultID != t.result.ID {
		return t, domain.ErrTurnCorrelation
	}
	if !evidence.Confirmed {
		return t, domain.ErrTurnUnsettled
	}
	if evidence.Sequence <= t.lastSequence {
		return t, domain.ErrTurnSequence
	}
	t.settled = true
	return t, nil
}

// SettlePrepared requires confirmed disposal before a document was bound.
func (t Turn) SettlePrepared(evidence DisposalEvidence) (Turn, error) {
	if !t.reserved || t.reservation != evidence.Reservation {
		return t, domain.ErrTurnCorrelation
	}
	if t.bound || t.question.Sent() || !t.hasResult || t.result.Outcome != CancelledOutcome {
		return t, domain.ErrTurnUnsettled
	}
	if evidence.ResultID != t.result.ID {
		return t, domain.ErrTurnCorrelation
	}
	if !evidence.Confirmed {
		return t, domain.ErrTurnUnsettled
	}
	t.settled = true
	return t, nil
}

func (t Turn) Reusable() bool {
	return t.hasResult && t.result.Outcome != UnknownOutcome && t.acknowledged && t.settled
}
