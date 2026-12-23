package route

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/domain/turn"
	turntasks "github.com/legrch/farol/modules/chat/infra/peer/task"
	taskclient "github.com/legrch/farol/modules/task/app/ports/client"
	taskrepo "github.com/legrch/farol/modules/task/app/ports/repo"
	owner "github.com/legrch/farol/modules/task/app/services/registry"
	turncontract "github.com/legrch/farol/modules/task/contracts/turn"
	stored "github.com/legrch/farol/modules/task/domain/registry"
)

var unstored = peer.TaskAnswer{Outcome: peer.TaskRefused, Code: "TASK_STATE_UNAVAILABLE"}

// fail makes the registry store nothing of the methods named; heal ends that.
func (w *world) fail(methods ...string) {
	w.tasks.mu.Lock()
	defer w.tasks.mu.Unlock()
	for _, method := range methods {
		w.tasks.answers[method] = unstored
	}
}

func (w *world) heal() {
	w.tasks.mu.Lock()
	defer w.tasks.mu.Unlock()
	clear(w.tasks.answers)
}

// since are the registry calls after the first n.
func (w *world) since(n int) []string { return w.tasks.seen()[n:] }

// owes is how many writes the thread owes.
func (w *world) owes(thread string) int {
	w.gate.Lock()
	defer w.gate.Unlock()
	if kept := w.service.debts[thread]; kept != nil {
		return len(kept.writes)
	}
	return 0
}

// quiet: nothing is owed, armed or counted.
func (w *world) quiet() {
	w.t.Helper()
	w.gate.Lock()
	debts, counted := len(w.service.debts), w.service.running
	w.gate.Unlock()
	if debts != 0 || counted != 0 || w.clock.armed() != 0 {
		w.t.Fatal("something was left", debts, counted, w.clock.armed())
	}
}

func TestAnOwedSettlementIsSentAgainUntilStored(t *testing.T) {
	w := newWorld(t)
	w.fail("settle")
	r := w.sent("t", "a")
	if settled := w.answer(r); *settled != (SettleResult{Host: turn.HostCompleted, Acknowledge: true}) {
		t.Fatal(settled)
	}
	// The pause before each alarm doubles up to half a minute.
	for _, pause := range []time.Duration{2, 4, 8, 16, 30, 30} {
		before := len(w.tasks.seen())
		w.clock.advance(pause*time.Second - time.Nanosecond)
		if len(w.since(before)) != 0 || w.clock.armed() != 1 {
			t.Fatal(pause, "sent early", w.since(before), w.clock.armed())
		}
		w.clock.advance(time.Nanosecond)
		if !slices.Equal(w.since(before), []string{"settle t 1 idle"}) || w.owes("t") != 1 {
			t.Fatal(pause, w.since(before), w.owes("t"))
		}
	}
	if w.tasks.wrote("t") != "" || w.host.changed() != 0 {
		t.Fatal(w.tasks.wrote("t"), w.host.changed())
	}
	w.heal()
	w.clock.advance(30 * time.Second)
	if w.tasks.wrote("t") != "idle" || w.host.changed() != 1 {
		t.Fatal(w.tasks.wrote("t"), w.host.changed())
	}
	w.quiet()
	// The next debt starts from the first pause again.
	w.fail("settle")
	w.settle(w.started("t", "b"), turn.PageUnknown)
	before := len(w.tasks.seen())
	w.clock.advance(2 * time.Second)
	if len(w.since(before)) != 1 {
		t.Fatal(w.since(before))
	}
}

func TestAnOwedCancelledResultGoesBeforeItsSettlement(t *testing.T) {
	w := newWorld(t)
	w.fail("finish", "settle")
	r := w.started("t", "a")
	if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled || w.owes("t") != 1 {
		t.Fatal(stop, w.owes("t"))
	}
	before := len(w.tasks.seen())
	w.settle(r, turn.PageNotSubmitted)
	// The settlement is not sent past the result, which still cannot be stored.
	if !slices.Equal(w.since(before), []string{"finish t 1 cancelled"}) || w.owes("t") != 2 {
		t.Fatal(w.since(before), w.owes("t"))
	}
	w.heal()
	before = len(w.tasks.seen())
	w.clock.advance(2 * time.Second)
	if !slices.Equal(w.since(before), []string{"finish t 1 cancelled", "settle t 1 outcome_unknown"}) ||
		w.tasks.wrote("t") != "cancelled" || len(w.tasks.faults) != 0 {
		t.Fatal(w.since(before), w.tasks.wrote("t"), w.tasks.faults)
	}
	w.quiet()
}

func TestBeginRepaysWhatTheThreadOwesFirst(t *testing.T) {
	for name, healed := range map[string]bool{"stored": true, "still not": false} {
		w := newWorld(t)
		w.fail("settle")
		w.answer(w.sent("t", "a"))
		if healed {
			w.heal()
		}
		got := w.admitted("t", "b")
		before := len(w.tasks.seen())
		begun, err := w.service.Begin(ctx, BeginCommand{got.Turn})
		if healed {
			if err != nil || begun.Epoch != 2 || !slices.Equal(w.since(before), []string{"settle t 1 idle", "begin t 2"}) ||
				w.host.changed() != 1 || w.owes("t") != 0 {
				t.Fatal(name, err, w.since(before), w.host.changed())
			}
			continue
		}
		if !errors.Is(err, turn.Code("TASK_STATE_UNAVAILABLE")) || errors.Is(err, ErrUnproven) {
			t.Fatal(name, err)
		}
		if !slices.Equal(w.since(before), []string{"settle t 1 idle"}) || w.records.has(keyOf("t", "b")) ||
			w.active() != 0 || len(w.service.turns) != 0 || w.owes("t") != 1 || w.clock.armed() != 1 {
			t.Fatal(name, w.since(before), w.owes("t"), w.clock.armed())
		}
	}
}

// A Begin refused for a debt takes no epoch: no successor began, so the Stop
// that is still out for the turn before counts when the page answers it.
func TestABeginRefusedForADebtKeepsTheStopThatIsOut(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	r := w.sent("t", "a")
	arrived, answer := w.page.held()
	w.fail("settle")
	cancelled := make(chan turn.Stop, 1)
	go func() { cancelled <- w.cancel("t", r.epoch) }()
	got(t, arrived)
	w.answer(r)
	next := w.admitted("t", "b")
	if _, err := w.service.Begin(ctx, BeginCommand{next.Turn}); !errors.Is(err, turn.Code("TASK_STATE_UNAVAILABLE")) {
		t.Fatal(err)
	}
	inspected, err := w.service.Inspect(ctx, InspectQuery{"t"})
	if err != nil || inspected.Epoch != r.epoch || inspected.Active != 0 || w.records.has(keyOf("t", "b")) {
		t.Fatal(inspected, err)
	}
	answer <- turn.StopCancelled
	if stop := got(t, cancelled); stop != turn.StopCancelled {
		t.Fatal(stop)
	}
	w.eventually("both are owed", func() bool { return w.owes("t") == 2 })
	w.heal()
	before := len(w.tasks.seen())
	w.clock.advance(2 * time.Second)
	if !slices.Equal(w.since(before), []string{"settle t 1 idle", "finish t 1 cancelled"}) || w.tasks.wrote("t") != "idle,cancelled" {
		t.Fatal(w.since(before), w.tasks.wrote("t"))
	}
	// The host's turn was released, so it is admitted and begins again.
	again := w.admitted("t", "b")
	if begun, err := w.service.Begin(ctx, BeginCommand{again.Turn}); err != nil || begun.Epoch != r.epoch+1 {
		t.Fatal(begun, err)
	}
	w.close()
	w.quiet()
}

// A write that was already in line can leave its debt after Begin numbered the
// turn. Nothing is begun past it either.
func TestABeginDoesNotPassAWriteThatFailsAheadOfIt(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	r := w.sent("t", "a")
	w.fail("settle")
	arrived, release := make(chan struct{}), make(chan struct{})
	w.at["tasks.settle"] = func() {
		close(arrived)
		<-release
	}
	settled := make(chan *SettleResult, 1)
	go func() { settled <- w.answer(r) }()
	got(t, arrived)
	next := w.admitted("t", "b")
	before := w.line("t")
	refused := make(chan error, 1)
	go func() {
		_, err := w.service.Begin(ctx, BeginCommand{next.Turn})
		refused <- err
	}()
	w.eventually("numbered", func() bool { return w.line("t") != before })
	close(release)
	got(t, settled)
	if err := got(t, refused); !errors.Is(err, turn.Code("TASK_STATE_UNAVAILABLE")) {
		t.Fatal(err)
	}
	if seen := w.tasks.seen(); slices.Contains(seen, "begin t 2") || w.records.has(keyOf("t", "b")) || w.owes("t") != 1 {
		t.Fatal(seen, w.owes("t"))
	}
	w.close()
}

// Nothing begins while something is owed, so a begun turn cannot meet a debt.
// Its launch would not pass one either.
func TestALaunchDoesNotPassAnOwedWrite(t *testing.T) {
	w := newWorld(t)
	got := w.begun("t", "a")
	sent := 0
	w.service.owe("t", owed{send: func() peer.TaskAnswer {
		sent++
		return unstored
	}})
	before := len(w.tasks.seen())
	if _, err := w.service.Start(ctx, StartCommand{got.Turn}); !errors.Is(err, turn.Code("TASK_STATE_UNAVAILABLE")) {
		t.Fatal(err)
	}
	// Neither the launch nor the settlement that ends the turn goes past it.
	if len(w.since(before)) != 0 || sent != 2 || w.owes("t") != 2 {
		t.Fatal(w.since(before), sent, w.owes("t"))
	}
}

// A newer ticket would make the registry refuse the result that is owed.
func TestNoTicketIsAskedWhileACancelResultIsOwed(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	r := w.started("t", "a")
	granted := w.grant(r)
	w.report(r, granted.Grant, turn.SendNothing)
	w.fail("finish")
	// Nothing was sent: cancelled without the page, and the result is owed.
	if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled || w.owes("t") != 1 {
		t.Fatal(stop, w.owes("t"))
	}
	// The press is found to have happened: only the page can stop it now.
	w.report(r, granted.Grant, turn.SendPressed)
	before := len(w.tasks.seen())
	if stop := w.cancel("t", r.epoch); stop != turn.StopChanged || w.page.asked() != 0 {
		t.Fatal(stop, w.page.asked())
	}
	if !slices.Equal(w.since(before), []string{"finish t 1 cancelled"}) || w.owes("t") != 1 {
		t.Fatal(w.since(before), w.owes("t"))
	}
	// Once it can be stored it goes first, and the page is asked.
	w.heal()
	before = len(w.tasks.seen())
	if stop := w.cancel("t", r.epoch); stop != turn.StopCancelled || w.page.asked() != 1 {
		t.Fatal(stop, w.page.asked())
	}
	want := []string{"finish t 1 cancelled", "start t 1", "finish t 1 cancelled"}
	if !slices.Equal(w.since(before), want) || w.tasks.wrote("t") != "cancelled,cancelled" {
		t.Fatal(w.since(before), w.tasks.wrote("t"))
	}
	w.close()
	w.quiet()
}

// The most a thread can owe is one settlement and one Cancel's result: the Stop
// that was out when its turn settled, and nothing of a later turn or Cancel.
func TestAThreadOwesNoMoreThanItsEndedTurn(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	r := w.sent("t", "a")
	arrived, answer := w.page.held()
	w.fail("finish", "settle")
	cancelled := make(chan turn.Stop, 1)
	go func() { cancelled <- w.cancel("t", r.epoch) }()
	got(t, arrived)
	w.answer(r)
	answer <- turn.StopCancelled
	if stop := got(t, cancelled); stop != turn.StopCancelled {
		t.Fatal(stop)
	}
	w.eventually("both are owed", func() bool { return w.owes("t") == 2 })
	for _, name := range []string{"b", "c", "d"} {
		next := w.admitted("t", name)
		if _, err := w.service.Begin(ctx, BeginCommand{next.Turn}); !errors.Is(err, turn.Code("TASK_STATE_UNAVAILABLE")) {
			t.Fatal(name, err)
		}
		for _, epoch := range []uint64{r.epoch, r.epoch + 1} {
			w.cancel("t", epoch)
		}
		w.clock.advance(time.Minute)
		if w.owes("t") != 2 {
			t.Fatal(name, w.owes("t"))
		}
	}
	w.heal()
	before := len(w.tasks.seen())
	w.clock.advance(time.Minute)
	if !slices.Equal(w.since(before), []string{"settle t 1 idle", "finish t 1 cancelled"}) {
		t.Fatal(w.since(before))
	}
	w.close()
	w.quiet()
}

// Only a write that certainly was not stored, and may be, is sent again: an
// unreadable one never, and any other refusal is final.
func TestOnlyAnUnstoredWriteIsSentAgain(t *testing.T) {
	answers := []peer.TaskAnswer{
		{Outcome: peer.TaskUnreadable},
		{Outcome: peer.TaskUnreadable, Code: "TASK_STATE_UNAVAILABLE"},
		{},
		{Outcome: peer.TaskRefused},
		{Outcome: peer.TaskRefused, Code: "TASK_TURN_STALE"},
		{Outcome: peer.TaskRefused, Code: "TASK_ROUTE_UNAVAILABLE"},
		{Outcome: peer.TaskRefused, Code: "TASK_OPERATION_IN_PROGRESS"},
	}
	for _, method := range []string{"settle", "finish"} {
		for _, given := range answers {
			// At once, and as the answer of a second attempt.
			for _, owedFirst := range []bool{false, true} {
				w := newWorld(t)
				if owedFirst {
					w.fail(method)
				} else {
					w.tasks.answers[method] = given
				}
				r := w.started("t", "a")
				w.cancel("t", r.epoch)
				w.settle(r, turn.PageNotSubmitted)
				before, changed := len(w.tasks.seen()), w.host.changed()
				if owedFirst {
					w.tasks.answers[method] = given
					w.clock.advance(2 * time.Second)
					sent := w.since(before)
					if len(sent) == 0 || w.owes("t") != 0 {
						t.Fatal(method, given, sent, w.owes("t"))
					}
					// What may have been written is announced.
					if refused := given.Outcome == peer.TaskRefused; method == "settle" && (w.host.changed() == changed) != refused {
						t.Fatal(method, given, w.host.changed())
					}
					before = len(w.tasks.seen())
				}
				w.clock.advance(time.Hour)
				w.begun("t", "b")
				if !slices.Equal(w.since(before), []string{"begin t 2"}) || w.owes("t") != 0 {
					t.Fatal(method, given, owedFirst, w.since(before))
				}
			}
		}
	}
}

func TestCloseSendsWhatIsOwedOnce(t *testing.T) {
	for name, healed := range map[string]bool{"stored": true, "still not": false} {
		before := runtime.NumGoroutine()
		w := newWorld(t)
		w.strict = false
		w.fail("settle")
		w.answer(w.sent("t", "a"))
		w.answer(w.sent("u", "a"))
		if healed {
			w.heal()
		}
		seen := len(w.tasks.seen())
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if result, err := w.service.Close(bounded, CloseCommand{}); err != nil || !result.Confirmed {
			t.Fatal(name, "not closed inside its context", result, err)
		}
		sent := w.since(seen)
		slices.Sort(sent)
		if !slices.Equal(sent, []string{"settle t 1 idle", "settle u 1 idle"}) || (w.tasks.wrote("t") == "idle") != healed {
			t.Fatal(name, sent, w.tasks.wrote("t"))
		}
		if w.clock.armed() != 0 || w.service.running != 0 {
			t.Fatal(name, w.clock.armed(), w.service.running)
		}
		w.close()
		w.clock.advance(time.Hour)
		if len(w.since(seen)) != 2 {
			t.Fatal(name, w.since(seen))
		}
		w.eventually("no goroutine is left", func() bool { return runtime.NumGoroutine() <= before })
	}
}

// A write that is out at the closing attempt holds no Close past its context,
// and a thread waits for no other.
func TestCloseWithAnOwedWriteThatDoesNotReturn(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	w.fail("settle")
	w.answer(w.sent("t", "a"))
	w.answer(w.sent("u", "a"))
	arrived, release := make(chan struct{}), make(chan struct{})
	w.at["tasks.settle"] = func() {
		close(arrived)
		<-release
	}
	seen := len(w.tasks.seen())
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	result, err := w.service.Close(short, CloseCommand{})
	if err != nil || result.Confirmed {
		t.Fatal(result, err)
	}
	got(t, arrived)
	w.eventually("the other thread was sent", func() bool { return len(w.since(seen)) > 0 })
	close(release)
	w.close()
	if len(w.since(seen)) != 2 || w.clock.armed() != 0 {
		t.Fatal(w.since(seen), w.clock.armed())
	}
}

// What is refused after Close began arms nothing.
func TestAWriteOwedAfterCloseArmsNoAlarm(t *testing.T) {
	w := newWorld(t)
	r := w.sent("t", "a")
	w.close()
	w.fail("settle")
	w.settle(r, turn.PageCompleted)
	if w.owes("t") != 1 || w.clock.armed() != 0 || w.service.running != 0 {
		t.Fatal(w.owes("t"), w.clock.armed(), w.service.running)
	}
}

func TestAnOwedWriteOfOneThreadHoldsNoOther(t *testing.T) {
	w := newWorld(t)
	w.strict = false
	w.fail("settle")
	w.answer(w.sent("t", "a"))
	w.heal()
	arrived, release := make(chan struct{}), make(chan struct{})
	w.at["tasks.settle"] = func() {
		close(arrived)
		<-release
	}
	rung := make(chan struct{})
	go func() {
		defer close(rung)
		w.clock.advance(2 * time.Second)
	}()
	got(t, arrived)
	w.answer(w.sent("u", "a"))
	w.begun("u", "b")
	if w.tasks.wrote("u") != "idle" || w.tasks.wrote("t") != "" {
		t.Fatal(w.tasks.wrote("u"), w.tasks.wrote("t"))
	}
	close(release)
	got(t, rung)
	if w.tasks.wrote("t") != "idle" {
		t.Fatal(w.tasks.wrote("t"))
	}
}

// disk is a live task store that saves nothing while it is full.
type disk struct {
	full  atomic.Bool
	state stored.Stored
}

func (d *disk) Own(context.Context) (taskrepo.Owned, bool, error) { return d, false, nil }
func (d *disk) Load(context.Context) (stored.Stored, bool, error) { return stored.Stored{}, false, nil }
func (d *disk) Save(_ context.Context, state stored.Stored, _ time.Time, _ taskrepo.Hold) error {
	if d.full.Load() {
		return taskrepo.ErrRegistryUnsaved
	}
	d.state = state
	return nil
}
func (d *disk) Confirm(context.Context, stored.Stored, *stored.Stored) error { return nil }
func (d *disk) Close() error                                                 { return nil }

func (d *disk) Acquire(context.Context) (taskclient.Hold, bool, error) { return d, false, nil }
func (d *disk) Verify() error                                          { return nil }
func (d *disk) Release() error                                         { return nil }

type ids struct{ made atomic.Int32 }

func (i *ids) New() (string, error) { return fmt.Sprintf("id-%d", i.made.Add(1)), nil }

// The task registry itself refuses a change it did not save with the one word
// that keeps it owed, and takes the same settlement and the same ticket later.
func TestOwedWritesReachTheTaskRegistryOnceItSaves(t *testing.T) {
	for name, test := range map[string]struct {
		end  func(*world, running)
		want stored.Lifecycle
	}{
		"a completed turn": {func(w *world, r running) { w.answer(r) }, stored.Idle},
		"a stopped turn": {func(w *world, r running) {
			w.cancel("t", r.epoch)
			w.settle(r, turn.PageNotSubmitted)
		}, stored.Cancelled},
	} {
		w := newWorld(t)
		files := &disk{}
		tasks := owner.New(owner.Dependencies{Repository: files, Lease: files, Clock: w.clock, IDs: &ids{}, Log: w.log,
			Gate: &gate{}})
		if _, err := tasks.Open(ctx, owner.OpenCommand{}); err != nil {
			t.Fatal(err)
		}
		parts := w.service.parts
		parts.Tasks = turntasks.New(turncontract.New(tasks), func() {})
		service, err := New(parts)
		if err != nil {
			t.Fatal(err)
		}
		w.service, w.strict = service, false
		r := w.started("t", "a")
		files.full.Store(true)
		test.end(w, r)
		if w.owes("t") == 0 || files.state.Tasks[0].Lifecycle != stored.Running {
			t.Fatal(name, w.owes("t"), files.state.Tasks)
		}
		files.full.Store(false)
		w.clock.advance(2 * time.Second)
		if w.owes("t") != 0 || files.state.Tasks[0].Lifecycle != test.want {
			t.Fatal(name, w.owes("t"), files.state.Tasks)
		}
		w.close()
		w.quiet()
	}
}
