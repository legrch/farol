package route

import (
	"testing"

	"github.com/legrch/farol/modules/chat/domain/turn"
)

// The answer is given once; only a report that nothing could be pressed asks
// again, and a page that never reports leaves a possible Send.
func TestGrantGivesOneSendAtATime(t *testing.T) {
	w := newWorld(t)
	r := w.started("t", "a")
	first := w.grant(r)
	if first.Permit != turn.Granted || w.grant(r).Permit != turn.DeniedSpent {
		t.Fatal(first)
	}
	if !w.report(r, first.Grant, turn.SendNothing) || w.report(r, first.Grant, turn.SendNothing) {
		t.Fatal("report")
	}
	second := w.grant(r)
	if second.Permit != turn.Granted || second.Grant == first.Grant || w.report(r, first.Grant, turn.SendNothing) {
		t.Fatal(second)
	}
	if permit := w.grant(running{id: r.id, epoch: r.epoch + 1}).Permit; permit != turn.DeniedStale {
		t.Fatal(permit)
	}
	// Never reported: the Cancel must ask the page.
	if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled || w.page.asked() != 1 {
		t.Fatal(stop, w.page.asked())
	}
}

// A denial ends the attempt: a Stop that came to nothing opens no later grant.
func TestGrantStaysDeniedAfterAStopDeniedIt(t *testing.T) {
	for _, evidence := range []turn.Stop{turn.StopChanged, turn.StopUnbound, turn.StopIdle} {
		for _, asks := range []bool{true, false} {
			w := newWorld(t)
			r := w.started("t", "a")
			first := w.grant(r)
			arrived, answer := w.page.held()
			done := make(chan turn.Stop, 1)
			w.strict = false
			go func() { done <- w.cancel("t", r.epoch) }()
			clicked := got(t, arrived)
			w.report(r, first.Grant, turn.SendNothing)
			want := turn.Granted
			if asks {
				want = turn.DeniedCancelled
				if permit := w.grant(r).Permit; permit != want || clicked != r.epoch {
					t.Fatal(evidence, permit)
				}
			}
			answer <- evidence
			if stop := got(t, done); stop != evidence {
				t.Fatal(evidence, stop)
			}
			// A page that did not ask while the Stop was out was denied nothing.
			if permit := w.grant(r).Permit; permit != want {
				t.Fatal(evidence, asks, permit)
			}
			w.close()
		}
	}
}
