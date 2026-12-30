package audit

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/fake"
)

// stuck is a log whose appends wait until released.
type stuck struct {
	*memory
	entered, release chan struct{}
}

func (s stuck) Append(entries []audit.Entry) error {
	s.entered <- struct{}{}
	<-s.release
	return s.memory.Append(entries)
}

func sticking(store *memory) stuck {
	return stuck{memory: store, entered: make(chan struct{}, 4), release: make(chan struct{})}
}

// lasting is a lifetime over service whose timers a test fires.
func lasting(s *Service) (*Lifetime, *fake.Timers) {
	timers := &fake.Timers{}
	l := &Lifetime{LifetimeDependencies: LifetimeDependencies{Log: s, Timers: timers, Gate: &sync.Mutex{}}}
	l.calls = &calls{gate: l.Gate, timers: timers}
	return l, timers
}

// expire fires the nth of the timers asked for with bound, once it is.
func expire(t *testing.T, timers *fake.Timers, bound time.Duration, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		seen := 0
		for i, each := range timers.Durations() {
			if each != bound {
				continue
			}
			if seen++; seen == n {
				if !timers.Fire(i, start) {
					t.Fatal("the wait was over", bound, n)
				}
				return
			}
		}
	}
	t.Fatal("nothing waits so long", bound, n)
}

func row(t *testing.T) AppendCommand {
	return AppendCommand{Writer: writer, Items: []Item{{Event: entry(t, 1, nil)}}}
}

func phases(store *memory) (found []string) {
	for _, each := range store.entries {
		if each.Lifecycle != nil {
			found = append(found, each.Kind+" "+each.Lifecycle.Phase+" "+each.Outcome)
		}
	}
	return found
}

func TestWhileOneCallIsLateNoOtherBegins(t *testing.T) {
	s, store, _ := composed(t)
	blocked := sticking(store)
	s.Repository = blocked
	l, timers := lasting(s)
	failed := make(chan error)
	go func() {
		_, err := l.Append(t.Context(), row(t))
		failed <- err
	}()
	<-blocked.entered
	expire(t, timers, callBound, 1)
	if err := <-failed; !errors.Is(err, ErrStalled) {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"append":   func() error { _, err := l.Append(t.Context(), row(t)); return err },
		"label":    func() error { _, err := l.Label(t.Context(), LabelCommand{}); return err },
		"notice":   func() error { _, err := l.Notice(t.Context(), NoticeCommand{}); return err },
		"flush":    func() error { _, err := l.Flush(t.Context(), FlushCommand{}); return err },
		"drain":    func() error { _, err := l.Drain(t.Context(), FlushCommand{}); return err },
		"snapshot": func() error { _, err := l.Snapshot(t.Context(), SnapshotQuery{}); return err },
		"lookup":   func() error { _, err := l.For(nil).Lookup(t.Context(), LookupQuery{}); return err },
	} {
		if err := call(); !errors.Is(err, errBusy) {
			t.Error(name, err)
		}
	}
	close(blocked.release)
	l.calls.join(t.Context())
	l.calls.closed = false
	if got, err := l.Append(t.Context(), row(t)); err != nil || got.Entries[0] != Kept || store.appends != 2 {
		t.Fatal(got, err, store.appends)
	}
}

func TestDrainEndsTheWorkThenBeginsTheStopThenFlushes(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	turned := false
	l.runner = &runner{cancel: func() {}, first: make(chan struct{}, 1), asked: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(l.runner.done)
		<-l.runner.asked
		turned = len(phases(store)) == 0
	}()
	if got, err := l.Flush(t.Context(), FlushCommand{Writer: writer}); err != nil || !got.Saved || phases(store) != nil {
		t.Fatal(got, err, phases(store))
	}
	if got, err := l.Drain(t.Context(), FlushCommand{Writer: writer}); err != nil || *got != (DrainResult{Saved: true, Drained: true}) || !turned {
		t.Fatal(got, err, turned)
	}
	l.Close()
	l.Stopped(true)
	l.Stopped(false)
	if got := phases(store); !slices.Equal(got, []string{"hub.stop started pending", "hub.stop observed done"}) {
		t.Fatal(got)
	}
}

func TestDrainWaitsOnlyShortlyForTheTurn(t *testing.T) {
	s, _, _ := composed(t)
	l, timers := lasting(s)
	cancelled := make(chan struct{})
	l.runner = &runner{cancel: func() { close(cancelled) }, first: make(chan struct{}, 1), asked: make(chan struct{}), done: make(chan struct{})}
	answered := make(chan *DrainResult)
	go func() {
		got, _ := l.Drain(t.Context(), FlushCommand{Writer: writer})
		answered <- got
	}()
	expire(t, timers, drainBound, 1)
	if got := <-answered; got == nil || !got.Saved || got.Drained {
		t.Fatal(got)
	}
	<-cancelled
}

func TestCloseAndStoppedAreBoundedOverAStuckWrite(t *testing.T) {
	s, store, _ := composed(t)
	blocked := sticking(store)
	defer close(blocked.release)
	s.Repository = blocked
	l, timers := lasting(s)
	go func() { _, _ = l.Drain(context.Background(), FlushCommand{Writer: writer}) }()
	<-blocked.entered
	for bound, wait := range map[time.Duration]func(){
		joinBound:    l.Close,
		stoppedBound: func() { l.Stopped(true) },
	} {
		over := make(chan struct{})
		go func() { wait(); close(over) }()
		n := 1
		if bound == drainBound {
			// Drain waited as long for the background work.
			n = 2
		}
		expire(t, timers, bound, n)
		<-over
	}
	if _, err := l.Snapshot(t.Context(), SnapshotQuery{}); !errors.Is(err, errBusy) {
		t.Fatal("a closed log began a call", err)
	}
}

func TestALaunchWithoutALogRunsNothingAndRefusesEveryCall(t *testing.T) {
	timers := &fake.Timers{}
	l := Open(t.Context(), LifetimeDependencies{Log: New(Dependencies{Gate: &sync.Mutex{}}), Timers: timers, Gate: &sync.Mutex{}})
	if len(timers.Durations()) != 0 {
		t.Fatal("work without a log")
	}
	if _, err := l.Drain(t.Context(), FlushCommand{}); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	l.Close()
	l.Stopped(true)
}

func TestTheWorkObservesUntilTheLifetimeCloses(t *testing.T) {
	s, store, now := composed(t)
	timers := &fake.Timers{}
	l := Open(t.Context(), LifetimeDependencies{Log: s, Timers: timers, Gate: &sync.Mutex{}})
	now.now = now.now.Add(audit.Day)
	pruned := store.pruned
	expire(t, timers, tick, 1)
	// The turn that was asked for ends before the close does.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		s.Gate.Lock()
		turned := store.pruned > pruned
		s.Gate.Unlock()
		if turned {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no turn")
		}
	}
	l.Close()
	select {
	case <-l.runner.done:
	default:
		t.Fatal("still running")
	}
}

// A desktop that ends without its closing flush leaves no later turn: what a
// batch lost reaches the disk as the backend closes.
func TestACloseWithoutAFlushStoresWhatABatchLost(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	if out, err := l.Append(t.Context(), AppendCommand{Writer: writer, Items: []Item{{Event: []byte(`{}`)}}}); err != nil || out.Entries[0] != refused {
		t.Fatal(out, err)
	}
	if store.counters[store.Writer()].DroppedEntries != 0 {
		t.Fatal("stored while the writer may still be given up")
	}
	l.Close()
	l.Stopped(true)
	if got := store.counters[store.Writer()].DroppedEntries; got != 1 {
		t.Fatal(got)
	}
}
