package audit

import (
	"errors"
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
	return AppendCommand{Writer: writer, Items: []audit.Item{{Event: entry(t, 1, nil)}}}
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
		"lookup":   func() error { _, err := l.For(nil).Lookup(t.Context(), audit.LookupQuery{}); return err },
	} {
		if err := call(); !errors.Is(err, errBusy) {
			t.Error(name, err)
		}
	}
	close(blocked.release)
	l.calls.join(t.Context())
	l.calls.closed = false
	if got, err := l.Append(t.Context(), row(t)); err != nil || got.Entries[0] != audit.AppendKept || store.appends != 2 {
		t.Fatal(got, err, store.appends)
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
