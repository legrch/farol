package route

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

func TestCancelBeforeAnySendTouchesNoPage(t *testing.T) {
	w := newWorld(t)
	r := w.started("t", "a")
	if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled || w.page.asked() != 0 {
		t.Fatal(stop)
	}
	if w.tasks.wrote("t") != "cancelled" || w.grant(r).Permit != turn.DeniedCancelled || w.host.changed() != 1 {
		t.Fatal(w.tasks.wrote("t"), w.host.changed())
	}
	if stop := w.cancel("t", r.epoch); stop != turn.StopIdle {
		t.Fatal(stop)
	}
	for _, stale := range []uint64{0, r.epoch + 1} {
		if stop := w.cancel("t", stale); stop != turn.StopChanged {
			t.Fatal(stale, stop)
		}
	}
	if len(w.tasks.seen()) != 4 {
		t.Fatal("a refusal wrote", w.tasks.seen())
	}
}

func TestCancelAsksThePageBetweenTheTwoRegistryCalls(t *testing.T) {
	for evidence, want := range map[turn.Stop]struct {
		stop turn.Stop
		task string
	}{
		turn.StopCancelled: {turn.StopCancelled, "cancelled"},
		turn.StopUnknown:   {turn.StopUnknown, "outcome_unknown"},
		turn.StopAsk:       {turn.StopUnknown, "outcome_unknown"},
		"":                 {turn.StopUnknown, "outcome_unknown"},
		turn.StopChanged:   {turn.StopChanged, ""},
		turn.StopUnbound:   {turn.StopUnbound, ""},
		turn.StopIdle:      {turn.StopIdle, ""},
	} {
		w := newWorld(t)
		w.strict = false
		r := w.sent("t", "a")
		w.page.stop = func(context.Context, string, uint64) turn.Stop {
			if seen := w.tasks.seen(); seen[len(seen)-1] != "start t 1" {
				t.Error("the page was asked without a ticket", seen)
			}
			return evidence
		}
		if stop := w.cancel("t", r.epoch); stop != want.stop || w.tasks.wrote("t") != want.task {
			t.Fatal(evidence, stop, w.tasks.wrote("t"))
		}
		w.close()
		if len(w.service.stops) != 0 {
			t.Fatal("a Stop was left out")
		}
		// Every write of a Cancel is announced, and nothing else.
		if wrote := want.task != ""; w.host.changed() != map[bool]int{true: 1}[wrote] {
			t.Fatal(evidence, w.host.changed())
		}
	}
}

// A click may have run where the page's answer was unreadable, or where the one
// who asked heard none: the turn's page is not asked again.
func TestAClickThatMayHaveRunIsTheTurnsOnlyOne(t *testing.T) {
	for name, waits := range map[string]bool{"unreadable": true, "lost": false} {
		w := newWorld(t)
		w.strict = false
		r := w.sent("t", "a")
		arrived, answer := w.page.held()
		asking, give := context.WithCancel(ctx)
		first := make(chan turn.Stop, 1)
		go func() {
			result, _ := w.service.Cancel(asking, CancelCommand{"t", r.epoch})
			first <- result.Stop
		}()
		got(t, arrived)
		if !waits {
			give()
		}
		if waits {
			answer <- turn.StopUnknown
		}
		if stop := got(t, first); stop != turn.StopUnknown {
			t.Fatal(name, stop)
		}
		if !waits {
			answer <- turn.StopUnknown
		}
		w.eventually("the Stop was answered", func() bool {
			w.gate.Lock()
			defer w.gate.Unlock()
			return len(w.service.stops) == 0
		})
		if stop := w.cancel("t", r.epoch); stop != turn.StopUnknown || w.page.asked() != 1 {
			t.Fatal(name, stop, w.page.asked())
		}
		give()
		w.close()
		if w.tasks.wrote("t") != "outcome_unknown" {
			t.Fatal(name, w.tasks.wrote("t"))
		}
	}
}

// watched says when a Cancel has come to wait for an answer.
type watched struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (w *watched) Done() <-chan struct{} {
	w.once.Do(func() { close(w.waiting) })
	return w.Context.Done()
}

// One Stop of a turn is out: every Cancel meanwhile gets its answer, also when
// the one who asked gave up.
func TestJoinedCancelsGetTheOneAnswer(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	r := w.sent("t", "a")
	arrived, answer := w.page.held()
	asking, give := context.WithCancel(ctx)
	first := make(chan turn.Stop, 1)
	go func() {
		result, _ := w.service.Cancel(asking, CancelCommand{"t", r.epoch})
		first <- result.Stop
	}()
	got(t, arrived)
	joined := make(chan turn.Stop, 8)
	join := func() {
		waiting := &watched{Context: ctx, waiting: make(chan struct{})}
		go func() {
			result, _ := w.service.Cancel(waiting, CancelCommand{"t", r.epoch})
			joined <- result.Stop
		}()
		got(t, waiting.waiting)
	}
	for range 3 {
		join()
	}
	give()
	if stop := got(t, first); stop != turn.StopUnknown {
		t.Fatal("the caller that gave up heard", stop)
	}
	// The turn settling does not end the Stop: a late Cancel still joins it.
	w.settle(r, turn.PageCompleted)
	join()
	answer <- turn.StopCancelled
	for range 4 {
		if stop := got(t, joined); stop != turn.StopCancelled {
			t.Fatal(stop)
		}
	}
	w.close()
	if w.page.asked() != 1 || w.tasks.wrote("t") != "outcome_unknown,cancelled" {
		t.Fatal(w.page.asked(), w.tasks.wrote("t"))
	}
}

// Without a ticket nothing is clicked, and the next Cancel asks again.
func TestCancelWithoutATicketClicksNothing(t *testing.T) {
	for _, outcome := range []peer.TaskOutcome{peer.TaskRefused, peer.TaskUnreadable} {
		w := newWorld(t)
		w.strict = false
		w.tasks.answers["start"] = peer.TaskAnswer{Outcome: outcome}
		r := w.sent("t", "a")
		if stop := w.cancel("t", r.epoch); stop != turn.StopChanged || w.page.asked() != 0 || w.tasks.wrote("t") != "" {
			t.Fatal(outcome, stop, w.page.asked())
		}
		delete(w.tasks.answers, "start")
		if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled || w.page.asked() != 1 {
			t.Fatal(outcome, stop)
		}
		w.close()
	}
}

// While the ticket is taken the turn can end and a successor be numbered. The
// successor's page is not this Cancel's to stop.
func TestCancelDoesNotClickASuccessor(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	r := w.sent("t", "a")
	taking, release := make(chan struct{}), make(chan struct{})
	w.at["tasks.start"] = func() {
		close(taking)
		<-release
	}
	cancelled := make(chan turn.Stop, 1)
	go func() { cancelled <- w.cancel("t", r.epoch) }()
	got(t, taking)
	before := w.line("t")
	ended := make(chan *SettleResult, 1)
	go func() { ended <- w.settle(r, turn.PageUnknown) }()
	w.eventually("settled", func() bool { return w.line("t") != before })
	next := w.admitted("t", "b")
	before = w.line("t")
	begun := make(chan error, 1)
	go func() {
		_, err := w.service.Begin(ctx, BeginCommand{next.Turn})
		begun <- err
	}()
	w.eventually("numbered", func() bool { return w.line("t") != before })
	close(release)
	if stop := got(t, cancelled); stop != turn.StopChanged || w.page.asked() != 0 {
		t.Fatal(stop, w.page.asked())
	}
	got(t, ended)
	if err := got(t, begun); err != nil {
		t.Fatal(err)
	}
	w.close()
	want := []string{"begin t 1", "launch t 1", "start t 1", "settle t 1 outcome_unknown", "begin t 2"}
	if !slices.Equal(w.tasks.seen(), want) || len(w.tasks.faults) != 0 {
		t.Fatal(w.tasks.seen(), w.tasks.faults)
	}
}
