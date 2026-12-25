package route

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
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

// The page holds a grant and has not dispatched yet. Close cannot take the grant
// back, so whatever the page then says, the record stays and the task is told
// nothing but unknown.
func TestCloseBetweenAGrantAndItsDispatch(t *testing.T) {
	for _, state := range []turn.PageState{turn.PageNotSubmitted, turn.PageCompleted, turn.PageUnknown} {
		w := newWorld(t)
		r := w.started("t", "a")
		w.grant(r)
		w.close()
		if len(w.tasks.writes["t"]) != 0 || w.grant(r).Permit != turn.DeniedDrained {
			t.Fatal(state, w.tasks.writes["t"])
		}
		settled := w.settle(r, state)
		if w.tasks.wrote("t") != "outcome_unknown" || !w.records.has(keyOf("t", "a")) || settled.Host != turn.HostNothing {
			t.Fatal(state, w.tasks.wrote("t"), settled)
		}
	}
}

// A proven Stop is the page's promise that the grant it holds is never used.
func TestProvenStopBetweenAGrantAndItsDispatch(t *testing.T) {
	for _, test := range []struct {
		name     string
		outcome  turn.Activation
		record   bool
		accepted bool
		log      string
	}{
		{"never reported", 0, true, false, ""},
		{"left unused", turn.SendWithheld, false, true, ""},
		{"pressed all the same", turn.SendPressed, true, true, string(turn.SendAfterStop)},
		{"answer lost", turn.SendLost, true, true, string(turn.SendAfterStop)},
	} {
		w := newWorld(t)
		r := w.started("t", "a")
		granted := w.grant(r)
		if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled || w.page.asked() != 1 {
			t.Fatal(test.name, "the page was not asked about a grant that is out", stop)
		}
		if test.outcome != 0 && w.report(r, granted.Grant, test.outcome) != test.accepted {
			t.Fatal(test.name, "report")
		}
		w.settle(r, turn.PageNotSubmitted)
		// The registry keeps the Cancel it recorded, over the unknown it is told.
		if w.tasks.wrote("t") != "cancelled" || !slices.Contains(w.tasks.seen(), "settle t 1 outcome_unknown") ||
			w.records.has(keyOf("t", "a")) != test.record || w.log.all() != test.log {
			t.Fatal(test.name, w.tasks.wrote("t"), w.tasks.seen(), w.log.all())
		}
	}
}

// lingering is the record store of a test that acts as a record is released.
type lingering struct {
	*memory
	releasing func(release func() repo.TurnRelease) repo.TurnRelease
}

func (l *lingering) Release(ctx context.Context, key string) repo.TurnRelease {
	return l.releasing(func() repo.TurnRelease { return l.memory.Release(ctx, key) })
}

// A Cancel is answered before the goroutine of its page attempt has left the
// Service: it takes the gate once more, to leave the count. A settlement that
// runs meanwhile calls its ports while that goroutine holds the gate, which is
// no call under it.
func TestASettlementBesideAStopThatIsStillLeaving(t *testing.T) {
	w := newWorld(t)
	records := &lingering{memory: w.records}
	parked, enter := make(chan struct{}), make(chan struct{})
	inside, leave := make(chan struct{}), make(chan struct{})
	records.releasing = func(release func() repo.TurnRelease) repo.TurnRelease {
		close(enter)
		got(t, inside)
		defer close(leave)
		if w.gate.mu.TryLock() {
			w.gate.mu.Unlock()
			t.Error("the attempt does not hold the gate")
		}
		return release()
	}
	w.service = w.open(records)
	r := w.started("t", "a")
	granted := w.grant(r)
	// Once the host is told of the Cancel, the attempt takes the gate to free its
	// place in the thread's line, and then to leave.
	test := goroutine()
	var told atomic.Bool
	var takes atomic.Int32
	w.at["host.changed"] = func() { told.Store(true) }
	w.gate.around = func(id uint64, take func()) {
		if id == test || !told.Load() || takes.Add(1) != 2 {
			take()
			return
		}
		close(parked)
		<-enter
		take()
		close(inside)
		<-leave
	}
	if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled {
		t.Fatal(stop)
	}
	got(t, parked)
	if !w.report(r, granted.Grant, turn.SendWithheld) {
		t.Fatal("report")
	}
	w.settle(r, turn.PageNotSubmitted)
	if w.records.has(keyOf("t", "a")) || w.tasks.wrote("t") != "cancelled" {
		t.Fatal(w.tasks.wrote("t"), w.tasks.seen())
	}
	w.close()
}

// Where the registry did not record the Cancel, a broken proof leaves unknown.
func TestBrokenProofWithAnUnwrittenCancelLeavesTheTaskUnknown(t *testing.T) {
	w := newWorld(t)
	w.tasks.answers["finish"] = peer.TaskAnswer{Outcome: peer.TaskRefused}
	r := w.started("t", "a")
	granted := w.grant(r)
	w.cancel("t", r.epoch)
	w.report(r, granted.Grant, turn.SendPressed)
	w.settle(r, turn.PageNotSubmitted)
	if w.tasks.wrote("t") != "outcome_unknown" || !w.records.has(keyOf("t", "a")) {
		t.Fatal(w.tasks.wrote("t"))
	}
}

func TestUnprovenStopBetweenAGrantAndItsDispatch(t *testing.T) {
	w := newWorld(t)
	w.page.stop = func(context.Context, string, uint64) turn.Stop { return turn.StopUnknown }
	r := w.started("t", "a")
	granted := w.grant(r)
	if stop := w.cancel("t", r.epoch); stop != turn.StopUnknown || w.grant(r).Permit != turn.DeniedCancelled {
		t.Fatal(stop)
	}
	// The click that may follow is no broken promise: none was made.
	w.report(r, granted.Grant, turn.SendPressed)
	w.settle(r, turn.PageNotSubmitted)
	if w.tasks.wrote("t") != "outcome_unknown,outcome_unknown" || !w.records.has(keyOf("t", "a")) || w.log.all() != "" {
		t.Fatal(w.tasks.wrote("t"), w.log.all())
	}
}

// A report of a Send that comes after the turn ended is not ignored in silence.
func TestALateReportOfASendIsLogged(t *testing.T) {
	w := newWorld(t)
	r := w.started("t", "a")
	granted := w.grant(r)
	w.settle(r, turn.PageUnknown)
	if w.report(r, granted.Grant, turn.SendWithheld) || w.log.all() != "" {
		t.Fatal(w.log.all())
	}
	if w.report(r, granted.Grant, turn.SendPressed) || w.log.all() != "route send report was not taken" {
		t.Fatal(w.log.all())
	}
}
