package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestFiveViewsSixthWaitsAndReuseNeedsAckAndSettlement(t *testing.T) {
	s, _, browser, _ := holder(t)
	handles := make([]*handle, 6)
	for n := range handles {
		handles[n] = admit(t, s, fmt.Sprint(n))
		applyOK(t, s, handles[n], enqueue())
	}
	for n := 0; n < 5; n++ {
		if _, err := prepareOn(s, context.Background(), 1000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := prepareOn(s, context.Background(), 1000); !errors.Is(err, domain.ErrTurnCapacity) {
		t.Fatal("sixth view allocated", err)
	}
	if p, _ := browser.counts(); p != 5 {
		t.Fatal("sixth native prepare")
	}
	h := handles[0]
	fixed := h.Binding()
	view, _ := s.queue.Snapshot(fixed.Identity())
	binding := view.Binding
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failure"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, accept(binding))
	applyOK(t, s, h, delta(binding, 1))
	if _, err := finishOn(s, context.Background(), h, binding, turn.Result{
		ID:      "result",
		Outcome: turn.Completed,
		Code:    "COMPLETED",
	}, []byte("answer")); err != nil {
		t.Fatal(err)
	}
	if _, err := applyOn(s, context.Background(), h, release(binding.Reservation)); !errors.Is(err, domain.ErrTurnUnsettled) {
		t.Fatal(err)
	}
	applyOK(t, s, h, acknowledge("result"))
	if _, err := applyOn(s, context.Background(), h, release(binding.Reservation)); !errors.Is(err, domain.ErrTurnUnsettled) {
		t.Fatal("ACK alone released slot", err)
	}
	applyOK(t, s, h, settle(turn.QuiescenceEvidence{
		Binding:   binding,
		ResultID:  "result",
		Sequence:  2,
		Confirmed: true,
	}))
	applyOK(t, s, h, release(binding.Reservation))
	next, err := prepareOn(s, context.Background(), 1000)
	if err != nil || next.Reservation.Ordinal != binding.Reservation.Ordinal || next.Reservation.Generation != binding.Reservation.Generation+1 || next.Reservation.Identity.TaskID != handles[5].fixed.TaskID {
		t.Fatal(next, err)
	}
	if h.Binding() != fixed {
		t.Fatal("slot reuse changed durable route")
	}
	expectCurrent(t, h, false)
	if _, err := s.queue.ActiveBinding(fixed.Identity()); !errors.Is(err, domain.ErrTurnNotFound) {
		t.Fatal("old route opened reused view", err)
	}
}

func TestOnlyASentTurnResumesOnOutput(t *testing.T) {
	s, _, browser, _ := holder(t)
	h := admit(t, s, "1")
	browser.prepareFault = "owner"
	prepared(t, s, h)
	expectCurrent(t, h, true)
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failed"); !errors.Is(err, domain.ErrTurnTransition) {
		t.Fatal("a turn that waits for its owner was sent", err)
	}
	browser.prepareFault = ""
	sent := admit(t, s, "2")
	binding := prepared(t, s, sent)
	if _, err := sendOn(s, context.Background(), sent, "prompt", 1000, "failed"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, sent, accept(binding))
	applyOK(t, s, sent, awaitOwner(binding))
	expectCurrent(t, sent, true)
	applyOK(t, s, sent, delta(binding, 1))
	view, err := s.queue.Snapshot(sent.fixed.Identity())
	if err != nil || view.Phase != turn.Running || view.LastSequence != 1 {
		t.Fatal("output did not resume the sent turn", view, err)
	}
}

// The repository tests store this sequence too, with the steps of older journals.
func TestLifecycleJournalExcludesPrivateTextThroughSlotRelease(t *testing.T) {
	const prompt = "fixture private prompt"
	const answer = "fixture private answer"
	s, j, _, results := holder(t)
	h := admit(t, s, "1")
	apply := func(next step) { t.Helper(); applyOK(t, s, h, next) }
	apply(enqueue())
	if _, err := prepareOn(s, context.Background(), 1000); err != nil {
		t.Fatal(err)
	}
	view, err := sendOn(s, context.Background(), h, prompt, 1000, "send-failure")
	if err != nil {
		t.Fatal(err)
	}
	b := view.Binding
	apply(accept(b))
	apply(delta(b, 1))
	if _, err := finishOn(s, context.Background(), h, b, turn.Result{
		ID:      "result",
		Outcome: turn.Completed,
		Code:    "COMPLETED",
	}, []byte(answer)); err != nil {
		t.Fatal(err)
	}
	apply(acknowledge("result"))
	apply(settle(turn.QuiescenceEvidence{
		Binding:   b,
		ResultID:  "result",
		Sequence:  2,
		Confirmed: true,
	}))
	apply(release(b.Reservation))

	want := []string{"admit", "enqueue", "reserve", "prepared", "dispatch", "send-settled", "accept", "delta", "finish", "acknowledge", "settle", "release"}
	if j.count() != len(want) || results.calls != 1 || string(results.payload) != answer {
		t.Fatal("incomplete terminal publication")
	}
	raw, err := json.Marshal(j.writes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), prompt) || strings.Contains(string(raw), answer) {
		t.Fatal("private text reached the journal")
	}
	for n, kind := range want {
		if w := j.writes[n]; string(w.Entry.Kind) != kind || w.Entry.Binding != h.fixed || w.Revision != uint64(n+1) {
			t.Fatal("unexpected transaction", n, w)
		}
	}
}

func TestInvalidClosedChangeCannotTouchJournalOrAnotherRoute(t *testing.T) {
	s, j, _, _ := holder(t)
	other := admit(t, s, "2")
	binding := running(t, s, other)
	h := admit(t, s, "1")
	writes := j.count()
	if _, err := applyOn(s, context.Background(), h, accept(turn.Binding{Reservation: turn.Reservation{Identity: route("other").Identity()}})); !errors.Is(err, domain.ErrTurnNotFound) {
		t.Fatal("unadmitted route", err)
	}
	before, err := s.queue.Snapshot(other.fixed.Identity())
	if err != nil {
		t.Fatal(err)
	}
	// The queue admits this step: only its answer names another turn.
	if _, err := applyOn(s, context.Background(), h, delta(binding, 2)); !errors.Is(err, domain.ErrLifecycleMismatch) {
		t.Fatal("crossed route", err)
	}
	after, err := s.queue.Snapshot(other.fixed.Identity())
	if err != nil || after != before || j.count() != writes {
		t.Fatal("invalid change persisted", err)
	}
}
