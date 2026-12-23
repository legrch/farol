package route

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/turn"
)

// Each of the three ways a write to the task registry can still be to come.
func TestDrainSaysThatAWriteIsStillOwed(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	owing := func(want bool) {
		t.Helper()
		if result, err := w.service.Drain(ctx, DrainCommand{}); err != nil || result.Owing != want {
			t.Fatal(result, err)
		}
	}
	// A settlement the registry did not store, and then did.
	r := w.sent("t", "a")
	other := w.sent("u", "a")
	owing(false)
	w.fail("settle")
	w.settle(r, turn.PageCompleted)
	owing(true)
	w.heal()
	w.gate.Lock()
	place := w.service.slot("t")
	w.gate.Unlock()
	place.run(func() { w.service.repay("t") })
	owing(false)
	// A write in the thread's line that is not owed.
	w.gate.Lock()
	place = w.service.slot("t")
	w.gate.Unlock()
	owing(true)
	place.run(func() {})
	owing(false)
	// A Stop that is out writes when the page answers.
	arrived, answer := w.page.held()
	stopped := make(chan turn.Stop, 1)
	go func() { stopped <- w.cancel("u", other.epoch) }()
	got(t, arrived)
	w.settle(other, turn.PageCompleted)
	owing(true)
	answer <- turn.StopCancelled
	got(t, stopped)
	owing(false)
	w.close()
}

func TestDrainRefusesWhatIsNewAndLetsATurnEnd(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	granting := w.started("u", "a")
	for range 2 {
		if _, err := w.service.Drain(ctx, DrainCommand{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.service.Receive(ctx, ReceiveCommand{requestOf("v", "a")}); !errors.Is(err, turn.ProviderClosed) {
		t.Fatal(err)
	}
	if _, err := w.service.Summarize(ctx, SummarizeCommand{"v"}); !errors.Is(err, turn.ProviderClosed) {
		t.Fatal(err)
	}
	if permit := w.grant(granting).Permit; permit != turn.DeniedDrained {
		t.Fatal(permit)
	}
	if settled := w.answer(r); settled.Host != turn.HostCompleted {
		t.Fatal(settled)
	}
}

// Close ends every open host side, ends the page attempt and leaves no alarm
// and no goroutine, however many call it at once.
func TestCloseEndsEverythingOnce(t *testing.T) {
	before := runtime.NumGoroutine()
	w := newWorld(t)
	w.strict = false
	r := w.sent("t", "a")
	waiting := w.admitted("u", "a")
	held := w.receive("v", "a")
	arrived, _ := w.page.held()
	cancelled := make(chan turn.Stop, 1)
	go func() { cancelled <- w.cancel("t", r.epoch) }()
	got(t, arrived)
	var closing sync.WaitGroup
	for range 8 {
		closing.Add(1)
		go func() {
			defer closing.Done()
			w.close()
			// Every Close returns only once nothing runs.
			if w.tasks.wrote("t") != "outcome_unknown" {
				t.Error("Close returned before the attempt ended")
			}
		}()
	}
	closing.Wait()
	if stop := got(t, cancelled); stop != turn.StopUnknown {
		t.Fatal(stop)
	}
	ends := w.host.endings()
	if len(ends) != 3 || w.clock.armed() != 0 || w.service.running != 0 || w.active() != 0 || w.records.has(keyOf("u", "a")) ||
		!w.records.has(keyOf("t", "a")) {
		t.Fatal(ends, w.clock.armed(), w.service.running)
	}
	// The reservation is still answered by its record, which is released.
	if _, err := w.service.Admit(ctx, AdmitCommand{held.Turn, intent}); !errors.Is(err, turn.ProviderClosed) ||
		w.records.has(keyOf("v", "a")) || w.clock.armed() != 0 {
		t.Fatal(err)
	}
	if _, err := w.service.Begin(ctx, BeginCommand{waiting.Turn}); !errors.Is(err, turn.TurnState) {
		t.Fatal(err)
	}
	// A page that ran on still settles.
	w.settle(r, turn.PageCompleted)
	w.close()
	if len(w.service.turns) != 0 {
		t.Fatal("turns were kept", len(w.service.turns))
	}
	w.eventually("no goroutine is left", func() bool { return runtime.NumGoroutine() <= before })
}

// A Cancel of a page that outlived the close is made by its caller: the closed
// owner starts nothing.
func TestCancelAfterCloseRunsOnItsCaller(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	w.close()
	before := runtime.NumGoroutine()
	if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled || w.tasks.wrote("t") != "cancelled" ||
		w.service.running != 0 || runtime.NumGoroutine() > before {
		t.Fatal(stop, w.tasks.wrote("t"), w.service.running)
	}
}

// An alarm that already rings when Close comes is waited for.
func TestCloseWaitsForARingingAlarm(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	w.admitted("t", "a")
	ringing, release := make(chan struct{}), make(chan struct{})
	w.at["host.ended"] = func() {
		close(ringing)
		<-release
	}
	go w.clock.advance(turn.Lifetime)
	got(t, ringing)
	closed := make(chan struct{})
	go func() {
		w.close()
		close(closed)
	}()
	w.eventually("Close waits", func() bool {
		w.gate.Lock()
		defer w.gate.Unlock()
		return w.service.quiet != nil
	})
	select {
	case <-closed:
		t.Fatal("Close returned while an expiry ran")
	default:
	}
	close(release)
	got(t, closed)
}

// shut is a Close whose caller has given up.
func (w *world) shut() bool {
	w.t.Helper()
	gone, cancel := context.WithCancel(ctx)
	cancel()
	result, err := w.service.Close(gone, CloseCommand{})
	if err != nil {
		w.t.Fatal(err)
	}
	return result.Confirmed
}

// A registry call that hangs, or a place in the line behind one, does not keep
// Close from answering; the call is neither cancelled nor overtaken.
func TestCloseEndsWithItsContextWhileTheRegistryHangs(t *testing.T) {
	for _, hung := range []string{"tasks.start", "tasks.finish"} {
		before := runtime.NumGoroutine()
		w := newWorld(t)
		w.strict = false
		w.page.stop = func(context.Context, string, uint64) turn.Stop { return turn.StopUnknown }
		r := w.sent("t", "a")
		blocked, release := make(chan struct{}), make(chan struct{})
		w.at[hung] = func() {
			close(blocked)
			<-release
		}
		answers := make(chan turn.Stop, 2)
		cancel := func() { answers <- w.cancel("t", r.epoch) }
		go cancel()
		got(t, blocked)
		calls := []string{"begin t 1", "launch t 1"}
		if hung == "tasks.finish" {
			// The turn's settlement waits for its place behind the hung write.
			place := w.line("t")
			go func() {
				w.settle(r, turn.PageCompleted)
				answers <- ""
			}()
			w.eventually("the settlement took its place", func() bool { return w.line("t") != place })
			calls = append(calls, "start t 1")
		}

		caller, give := context.WithCancel(ctx)
		closed := make(chan bool, 1)
		go func() {
			result, _ := w.service.Close(caller, CloseCommand{})
			closed <- result.Confirmed
		}()
		w.eventually("Close waits", func() bool {
			w.gate.Lock()
			defer w.gate.Unlock()
			return w.service.quiet != nil
		})
		give()
		if got(t, closed) || w.shut() {
			t.Fatal(hung, "confirmed while a call hangs")
		}
		if _, err := w.service.Receive(ctx, ReceiveCommand{requestOf("u", "a")}); !errors.Is(err, turn.ProviderClosed) {
			t.Fatal(hung, err)
		}
		if seen := w.tasks.seen(); !slices.Equal(seen, calls) {
			t.Fatal(hung, "a call passed the hung one", seen)
		}
		close(release)
		w.close()
		got(t, answers)
		if hung == "tasks.finish" {
			got(t, answers)
		}
		if len(w.tasks.faults) != 0 || len(w.service.writes) != 0 || w.service.running != 0 {
			t.Fatal(hung, w.tasks.faults, len(w.service.writes))
		}
		w.eventually("no goroutine is left", func() bool { return runtime.NumGoroutine() <= before })
	}
}
