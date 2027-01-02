package journal

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestRetirementCopyIsDetachedAndComparisonIsExact(t *testing.T) {
	write := func() RetirementWrite {
		return RetirementWrite{
			Scope: Scope{
				ProfileID:         "profile",
				BackendGeneration: "backend",
			},
			Root: Root{
				Device:   1,
				Inode:    2,
				OwnerUID: 3,
			},
			PreviousRevision: 4,
			Revision:         5,
			Turns:            []RetirementTurn{{ReleasedRevision: 5}},
		}
	}
	original := write()
	copied := CopyRetirement(original)
	if !SameRetirement(original, copied) {
		t.Fatal("copy differs from original")
	}
	copied.Turns[0].ReleasedRevision = 6
	if original.Turns[0].ReleasedRevision != 5 {
		t.Fatal("copy shares turn storage")
	}
	if empty := CopyRetirement(RetirementWrite{Turns: []RetirementTurn{}}); empty.Turns == nil {
		t.Fatal("copy lost the known-empty turn list")
	}
	if CopyRetirement(RetirementWrite{}).Turns != nil {
		t.Fatal("copy invented a turn list")
	}
	for name, change := range map[string]func(*RetirementWrite){
		"scope":    func(w *RetirementWrite) { w.Scope.BackendGeneration = "other" },
		"root":     func(w *RetirementWrite) { w.Root.Inode++ },
		"previous": func(w *RetirementWrite) { w.PreviousRevision++ },
		"revision": func(w *RetirementWrite) { w.Revision++ },
		"missing":  func(w *RetirementWrite) { w.Turns = nil },
		"count":    func(w *RetirementWrite) { w.Turns = append(w.Turns, RetirementTurn{}) },
		"turn":     func(w *RetirementWrite) { w.Turns[0].AcknowledgedRevision++ },
	} {
		changed := write()
		change(&changed)
		if SameRetirement(write(), changed) || SameRetirement(changed, write()) {
			t.Fatal("changed retirement compared equal:", name)
		}
	}
	empty := write()
	empty.Turns = []RetirementTurn{}
	absent := empty
	absent.Turns = nil
	if SameRetirement(empty, absent) || SameRetirement(absent, empty) {
		t.Fatal("absent and known-empty turn lists compared equal")
	}
	if SameRetirement(RetirementWrite{}, RetirementWrite{}) {
		t.Fatal("absent turn lists compared equal")
	}
}

func TestARetiringTurnMustHaveNothingLeftToDo(t *testing.T) {
	binding := turn.Binding{
		Reservation: turn.Reservation{
			Ordinal:    1,
			Generation: 1,
		},
		Document: turn.Document{ViewID: "view"},
	}
	released := func() RetirementTurn {
		return RetirementTurn{
			Snapshot: turn.Snapshot{
				Phase:        turn.Delivered,
				Reserved:     true,
				Bound:        true,
				Binding:      binding,
				SendIntent:   true,
				LastSequence: 4,
				HasResult:    true,
				Result: turn.Result{
					ID:      "result",
					Outcome: turn.Completed,
				},
				DeliveryAcknowledged: true,
				LifecycleSettled:     true,
			},
			AcknowledgedRevision: 1,
			SettledRevision:      2,
			ReleasedRevision:     3,
			Quiescence: turn.QuiescenceEvidence{
				Binding:   binding,
				ResultID:  "result",
				Sequence:  5,
				Confirmed: true,
			},
		}
	}
	cancelled := func() RetirementTurn {
		return RetirementTurn{
			Snapshot: turn.Snapshot{
				Phase:     turn.Cancelled,
				HasResult: true,
				Result: turn.Result{
					ID:      "result",
					Outcome: turn.CancelledOutcome,
					Code:    "NOT_DISPATCHED",
				},
				DeliveryAcknowledged: true,
				LifecycleSettled:     true,
			},
			AcknowledgedRevision: 1,
		}
	}
	for name, c := range map[string]struct {
		turn    func() RetirementTurn
		change  func(*RetirementTurn)
		settled bool
	}{
		"released":             {released, func(*RetirementTurn) {}, true},
		"never dispatched":     {cancelled, func(*RetirementTurn) {}, true},
		"no result":            {released, func(t *RetirementTurn) { t.Snapshot.HasResult = false }, false},
		"unknown phase":        {released, func(t *RetirementTurn) { t.Snapshot.Phase = turn.Unknown }, false},
		"unknown outcome":      {released, func(t *RetirementTurn) { t.Snapshot.Result.Outcome = turn.UnknownOutcome }, false},
		"not delivered":        {released, func(t *RetirementTurn) { t.Snapshot.DeliveryAcknowledged = false }, false},
		"not settled":          {released, func(t *RetirementTurn) { t.Snapshot.LifecycleSettled = false }, false},
		"open call":            {released, func(t *RetirementTurn) { t.Snapshot.OutstandingCallID = "call" }, false},
		"no acknowledgement":   {released, func(t *RetirementTurn) { t.AcknowledgedRevision = 0 }, false},
		"not released":         {released, func(t *RetirementTurn) { t.ReleasedRevision = 0 }, false},
		"no settlement":        {released, func(t *RetirementTurn) { t.SettledRevision = 0 }, false},
		"no document":          {released, func(t *RetirementTurn) { t.Snapshot.Bound = false }, false},
		"unconfirmed":          {released, func(t *RetirementTurn) { t.Quiescence.Confirmed = false }, false},
		"other binding":        {released, func(t *RetirementTurn) { t.Quiescence.Binding.Document.ViewID = "other" }, false},
		"other result":         {released, func(t *RetirementTurn) { t.Quiescence.ResultID = "other" }, false},
		"early quiescence":     {released, func(t *RetirementTurn) { t.Quiescence.Sequence = 4 }, false},
		"sent, unreserved":     {cancelled, func(t *RetirementTurn) { t.Snapshot.SendIntent = true }, false},
		"failed, unreserved":   {cancelled, func(t *RetirementTurn) { t.Snapshot.Result.Outcome = turn.Failed }, false},
		"another cancel code":  {cancelled, func(t *RetirementTurn) { t.Snapshot.Result.Code = "OTHER" }, false},
		"settled, unreserved":  {cancelled, func(t *RetirementTurn) { t.SettledRevision = 2 }, false},
		"released, unreserved": {cancelled, func(t *RetirementTurn) { t.ReleasedRevision = 3 }, false},
		"witness, unreserved":  {cancelled, func(t *RetirementTurn) { t.Quiescence.Confirmed = true }, false},
	} {
		item := c.turn()
		c.change(&item)
		if item.Settled() != c.settled {
			t.Error(name)
		}
	}
}
