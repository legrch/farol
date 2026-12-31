package journal

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// RetirementTurn retains original committed cleanup witnesses and the exact
// revisions of explicit delivery ACK and slot release. Booleans in Snapshot are
// projections and cannot replace these witnesses. An unreserved NOT_DISPATCHED
// cancellation needs no browser witness or release.
type RetirementTurn struct {
	Binding                                                 turn.TurnBinding
	Snapshot                                                turn.Snapshot
	AcknowledgedRevision, SettledRevision, ReleasedRevision uint64
	Quiescence                                              turn.QuiescenceEvidence
	Disposal                                                turn.DisposalEvidence
	ResultPublication                                       ResultPublication `json:",omitzero"`
}

// Settled reports whether the turn, its revisions and its evidence leave nothing
// to do: an ended and acknowledged turn whose reservation, if it has one, was
// settled and released.
func (t RetirementTurn) Settled() bool {
	view := t.Snapshot
	if !view.HasResult || view.Phase == turn.Unknown || view.Result.Outcome == turn.UnknownOutcome || !view.DeliveryAcknowledged || !view.LifecycleSettled || view.OutstandingCallID != "" || t.AcknowledgedRevision == 0 {
		return false
	}
	if view.Reserved {
		if t.ReleasedRevision == 0 || t.SettledRevision == 0 {
			return false
		}
		// Without a document nothing can settle the reservation.
		return view.Bound && t.Quiescence.Confirmed && t.Quiescence.Binding == view.Binding && t.Quiescence.ResultID == view.Result.ID && t.Quiescence.Sequence > view.LastSequence
	}
	return !view.SendIntent && view.Result.Outcome == turn.CancelledOutcome && view.Result.Code == "NOT_DISPATCHED" && t.SettledRevision == 0 && t.ReleasedRevision == 0 && t.Quiescence == (turn.QuiescenceEvidence{})
}

type RetirementWrite struct {
	Scope                      Scope
	Root                       Root
	PreviousRevision, Revision uint64
	Turns                      []RetirementTurn
}

type RetirementReceipt struct {
	Write             RetirementWrite
	PublicationDigest [32]byte
}

func CopyRetirement(w RetirementWrite) RetirementWrite {
	if w.Turns != nil {
		w.Turns = append([]RetirementTurn{}, w.Turns...)
	}
	return w
}

func SameRetirement(a, b RetirementWrite) bool {
	if a.Scope != b.Scope || a.Root != b.Root || a.PreviousRevision != b.PreviousRevision || a.Revision != b.Revision || a.Turns == nil || b.Turns == nil || len(a.Turns) != len(b.Turns) {
		return false
	}
	for n := range a.Turns {
		if a.Turns[n] != b.Turns[n] {
			return false
		}
	}
	return true
}
