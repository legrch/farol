package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestFiveViewsSixthWaitsAndReuseNeedsAckAndSettlement(t *testing.T) {
	s, _, browser, _ := owner(t)
	handles := make([]*Handle, 6)
	for n := range handles {
		handles[n] = admit(t, s, fmt.Sprint(n))
		applyOK(t, s, handles[n], change{Action: actionEnqueue})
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
	view, _ := s.queue.Snapshot(fixed.Identity())
	binding := view.Binding
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failure"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, change{Action: actionAccept, Binding: binding})
	applyOK(t, s, h, change{Action: actionDelta, Binding: binding, Sequence: 1})
	if _, err := finishOn(s, context.Background(), h, binding, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("answer")); err != nil {
		t.Fatal(err)
	}
	if _, err := applyOn(s, context.Background(), h, change{Action: actionRelease, Reservation: binding.Reservation}); !errors.Is(err, turn.Unsettled) {
		t.Fatal(err)
	}
	applyOK(t, s, h, change{Action: actionAcknowledge, ResultID: "result"})
	if _, err := applyOn(s, context.Background(), h, change{Action: actionRelease, Reservation: binding.Reservation}); !errors.Is(err, turn.Unsettled) {
		t.Fatal("ACK alone released slot", err)
	}
	applyOK(t, s, h, change{Action: actionSettle, Quiescence: turn.QuiescenceEvidence{Binding: binding, ResultID: "result", Sequence: 2, Confirmed: true}})
	applyOK(t, s, h, change{Action: actionRelease, Reservation: binding.Reservation})
	next, err := prepareOn(s, context.Background(), 1000)
	if err != nil || next.Lease.SlotOrdinal != binding.Reservation.Ordinal || next.Lease.SlotGeneration != binding.Reservation.Generation+1 || next.Lease.Identity.TaskID != handles[5].fixed.TaskID {
		t.Fatal(next, err)
	}
	if h.Binding() != fixed {
		t.Fatal("slot reuse changed durable route")
	}
	expectCurrent(t, h, false)
	if _, err := s.queue.ActiveBinding(fixed.Identity()); !errors.Is(err, turn.NotFound) {
		t.Fatal("old route opened reused view", err)
	}
}

func TestOwnerRequiredAndComputerCallHistoryRemainDistinct(t *testing.T) {
	s, _, browser, _ := owner(t)
	h := admit(t, s, "1")
	browser.prepareFault = "owner"
	binding := prepared(t, s, h)
	expectCurrent(t, h, true)
	historicalOK(t, h, Resume, binding, "")
	if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failed"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, change{Action: actionAccept, Binding: binding})
	applyOK(t, s, h, change{Action: actionAwaitOwner, Binding: binding})
	expectCurrent(t, h, true)
	historicalOK(t, h, Resume, binding, "")
	historicalOK(t, h, RequestComputer, binding, "call")
	if _, err := applyOn(s, context.Background(), h, change{Action: actionDelta, Binding: binding, Sequence: 1}); !errors.Is(err, turn.Transition) {
		t.Fatal("output crossed outstanding call", err)
	}
	historicalOK(t, h, ResolveComputer, binding, "call")
	if err := historical(context.Background(), h, RequestComputer, binding, "call"); !errors.Is(err, turn.Conflict) {
		t.Fatal("used call lost across candidates", err)
	}
}

func applyOn(s *Service, ctx context.Context, h *Handle, change change) (*turn.Snapshot, error) {
	if h.owner != s {
		return nil, Invalid
	}
	return h.transition(ctx, change)
}

// Only old journals include resumptions and Computer calls. Exercise the
// owner's normal writer and retirement proof without a public transition API.
const (
	Resume          action = "resume"
	RequestComputer action = "request-computer"
	ResolveComputer action = "resolve-computer"
)

func historicalOK(t *testing.T, h *Handle, step action, binding turn.Binding, callID string) {
	t.Helper()
	if err := historical(context.Background(), h, step, binding, callID); err != nil {
		t.Fatal(err)
	}
}

func historical(ctx context.Context, h *Handle, step action, binding turn.Binding, callID string) error {
	s := h.owner
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		entry := repo.JournalEntry{Kind: string(step), Binding: h.fixed, Before: before, CallID: callID}
		var err error
		switch step {
		case Resume:
			entry.After, err = q.Resume(binding)
		case RequestComputer:
			entry.After, err = q.RequestComputer(binding, callID)
		case ResolveComputer:
			entry.After, err = q.ResolveComputer(binding, callID)
		default:
			return repo.JournalEntry{}, Invalid
		}
		return entry, err
	})
	if err != nil {
		return err
	}
	return s.commit(ctx, m, true)
}

// This sequence also has a stored journal fixture in the repository tests.
func TestLifecycleJournalExcludesPrivateTextThroughSlotRelease(t *testing.T) {
	const prompt = "fixture private prompt"
	const answer = "fixture private answer"
	s, j, _, results := owner(t)
	h := admit(t, s, "1")
	apply := func(change change) { t.Helper(); applyOK(t, s, h, change) }
	apply(change{Action: actionEnqueue})
	if _, err := prepareOn(s, context.Background(), 1000); err != nil {
		t.Fatal(err)
	}
	view, err := sendOn(s, context.Background(), h, prompt, 1000, "send-failure")
	if err != nil {
		t.Fatal(err)
	}
	b := view.Binding
	apply(change{Action: actionAccept, Binding: b})
	historicalOK(t, h, RequestComputer, b, "call")
	historicalOK(t, h, ResolveComputer, b, "call")
	apply(change{Action: actionAwaitOwner, Binding: b})
	historicalOK(t, h, Resume, b, "")
	apply(change{Action: actionDelta, Binding: b, Sequence: 1})
	if _, err := finishOn(s, context.Background(), h, b, turn.Result{ID: "result", Outcome: turn.Completed, Code: "COMPLETED"}, []byte(answer)); err != nil {
		t.Fatal(err)
	}
	apply(change{Action: actionAcknowledge, ResultID: "result"})
	apply(change{Action: actionSettle, Quiescence: turn.QuiescenceEvidence{Binding: b, ResultID: "result", Sequence: 2, Confirmed: true}})
	apply(change{Action: actionRelease, Reservation: b.Reservation})

	want := []string{"admit", "enqueue", "reserve", "prepared", "dispatch", "send-settled", "accept", "request-computer", "resolve-computer", "await-owner", "resume", "delta", "finish", "acknowledge", "settle", "release"}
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
		if w := j.writes[n]; w.Entry.Kind != kind || w.Entry.Binding != h.fixed || w.Revision != uint64(n+1) {
			t.Fatal("unexpected transaction", n, w)
		}
	}
}
