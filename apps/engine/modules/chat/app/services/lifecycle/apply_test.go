package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestFiveViewsSixthWaitsAndReuseNeedsAckAndSettlement(t *testing.T) {
	s, _, browser, _ := owner(t)
	handles := make([]*Handle, 6)
	for n := range handles {
		handles[n] = admit(t, s, fmt.Sprint(n))
		applyOK(t, s, handles[n], Change{Action: Enqueue})
	}
	for n := 0; n < 5; n++ {
		if _, err := prepareOn(s, context.Background(), 1000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, turn.Capacity) {
		t.Fatal("sixth view allocated", err)
	}
	if p, _ := browser.counts(); p != 5 {
		t.Fatal("sixth native prepare")
	}
	h := handles[0]
	fixed := h.Binding()
	view, _ := s.queue.Snapshot(identity(fixed))
	binding := view.Binding
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failure"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Accept, Binding: binding})
	applyOK(t, s, h, Change{Action: Delta, Binding: binding, Sequence: 1})
	if _, err := finishOn(s, context.Background(), h, binding, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("answer")); err != nil {
		t.Fatal(err)
	}
	if _, err := applyOn(s, context.Background(), h, Change{Action: Release, Reservation: binding.Reservation}); !errors.Is(err, turn.Unsettled) {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "result"})
	if _, err := applyOn(s, context.Background(), h, Change{Action: Release, Reservation: binding.Reservation}); !errors.Is(err, turn.Unsettled) {
		t.Fatal("ACK alone released slot", err)
	}
	applyOK(t, s, h, Change{Action: Settle, Quiescence: turn.QuiescenceEvidence{Binding: binding, ResultID: "result", Sequence: 2, Confirmed: true}})
	applyOK(t, s, h, Change{Action: Release, Reservation: binding.Reservation})
	next, err := prepareOn(s, context.Background(), 1000)
	if err != nil || next.Lease.SlotOrdinal != binding.Reservation.Ordinal || next.Lease.SlotGeneration != binding.Reservation.Generation+1 || next.Lease.Identity.TaskID != handles[5].fixed.TaskID {
		t.Fatal(next, err)
	}
	if h.Binding() != fixed {
		t.Fatal("slot reuse changed durable route")
	}
	expectCurrent(t, h, false)
	if _, err := s.queue.ActiveBinding(identity(fixed)); !errors.Is(err, turn.NotFound) {
		t.Fatal("old route opened reused view", err)
	}
}

func TestOwnerRequiredAndComputerCallHistoryRemainDistinct(t *testing.T) {
	s, _, browser, _ := owner(t)
	h := admit(t, s, "1")
	browser.prepareFault = "owner"
	binding := prepared(t, s, h)
	expectCurrent(t, h, true)
	applyOK(t, s, h, Change{Action: Resume, Binding: binding})
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failed"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, Change{Action: Accept, Binding: binding})
	applyOK(t, s, h, Change{Action: AwaitOwner, Binding: binding})
	expectCurrent(t, h, true)
	applyOK(t, s, h, Change{Action: Resume, Binding: binding})
	applyOK(t, s, h, Change{Action: RequestComputer, Binding: binding, CallID: "call"})
	if _, err := applyOn(s, context.Background(), h, Change{Action: Delta, Binding: binding, Sequence: 1}); !errors.Is(err, turn.Transition) {
		t.Fatal("output crossed outstanding call", err)
	}
	applyOK(t, s, h, Change{Action: ResolveComputer, Binding: binding, CallID: "call"})
	if _, err := applyOn(s, context.Background(), h, Change{Action: RequestComputer, Binding: binding, CallID: "call"}); !errors.Is(err, turn.Conflict) {
		t.Fatal("used call lost across candidates", err)
	}
}

func applyOn(s *Service, ctx context.Context, h *Handle, change Change) (*turn.Snapshot, error) {
	r, err := s.Apply(ctx, ApplyCommand{Admission: h, Change: change})
	if r == nil {
		return nil, err
	}
	return &r.Turn, err
}
