package handoff

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// held is a run whose next operation waits until the test lets it go.
func held(t *testing.T, s *serving, call func() error) (release func(), answered <-chan error) {
	t.Helper()
	inside, resume := make(chan struct{}), make(chan struct{})
	s.scripted.during = func(capability.HandoffCaller) { close(inside); <-resume }
	out := make(chan error, 1)
	go func() { out <- call() }()
	<-inside
	release = sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	return release, out
}

// retiring runs Retire aside and waits until it takes no more calls.
func retiring(t *testing.T, run *Run) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run.Retire(context.Background()) }()
	for deadline := time.Now().Add(5 * time.Second); !run.retiring(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never closed")
		}
	}
	return done
}

func pending(t *testing.T, what string, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatal(what, err)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRetireWaitsForAChangeUnderWayAndTakesNoMore(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	release, answered := held(t, s, s.create)
	retired := retiring(t, s.Run)
	if err := s.catalogue(); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	pending(t, "retired over a change under way", retired)
	if s.retired.Load() != 0 {
		t.Fatal("the lifetime ended under a change")
	}
	// A second caller waits for the first and is told the same.
	again := retiring(t, s.Run)
	pending(t, "a second end did not wait", again)
	release()
	if err := <-retired; err != nil || <-again != nil || s.retired.Load() != 1 || <-answered != nil {
		t.Fatal(err, s.retired.Load())
	}
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal("the lifetime was ended twice", err, s.retired.Load())
	}
}

// Settle is the first part of the end: it takes no more, waits for the change and
// ends no lifetime. What it could not wait for stays unknown in Retire.
func TestSettleWaitsForAChangeAndEndsNoLifetime(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	release, answered := held(t, s, s.create)
	settled := make(chan struct{})
	go func() { s.Settle(context.Background()); close(settled) }()
	select {
	case <-settled:
		t.Fatal("settled over a change under way")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	<-settled
	if <-answered != nil || s.retired.Load() != 0 {
		t.Fatal("the lifetime was ended", s.retired.Load())
	}
	if err := s.catalogue(); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal(err, s.retired.Load())
	}
	(*Run)(nil).Settle(context.Background())

	s = served(Rights{See: true, Control: true}, nil)
	s.patience = 20 * time.Millisecond
	release, _ = held(t, s, s.create)
	s.Settle(context.Background())
	release()
	if err := s.Retire(context.Background()); !errors.Is(err, task.ErrUnknown) || s.retired.Load() != 1 {
		t.Fatal("a change that outlasted the wait", err, s.retired.Load())
	}
}

// A change taken before the end of the run may still wait to be sent. It then
// sends nothing: no work starts under a Quit. A stop goes on, for it ends work.
func TestAChangeThatWaitsSendsNothingOnceTheRunEnds(t *testing.T) {
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			s := served(Rights{See: true, Control: true}, nil)
			inside, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			t.Cleanup(release)
			var before, after error
			s.scripted.during = func(caller capability.HandoffCaller) {
				before = caller(context.Background())
				close(inside)
				<-resume
				after = caller(context.Background())
			}
			answered := make(chan struct{})
			go func() {
				defer close(answered)
				_, _ = change(context.Background(), s.connector())
			}()
			<-inside
			retired := retiring(t, s.Run)
			release()
			<-answered
			if err := <-retired; err != nil {
				t.Fatal(err)
			}
			var want error
			if name != "stop" {
				want = task.ErrUnavailable
			}
			if before != nil || !errors.Is(after, want) {
				t.Fatal(before, after)
			}
		})
	}
}

// Either end may begin while the lease is asked for the last time before a change is
// sent. A stop outlives only the end of the run.
func TestAnEndDuringTheLastCheckSendsNothing(t *testing.T) {
	for name, change := range changes {
		for ending, begin := range map[string]func(*testing.T, *serving) <-chan error{
			"run":       func(t *testing.T, s *serving) <-chan error { return retiring(t, s.Run) },
			"connector": func(_ *testing.T, s *serving) <-chan error { s.slotted.stopped.Store(true); return nil },
		} {
			t.Run(name+" "+ending, func(t *testing.T) {
				s := served(Rights{See: true, Control: true}, nil)
				var retired <-chan error
				var last error
				s.scripted.during = func(caller capability.HandoffCaller) {
					s.slotted.asked = sync.OnceFunc(func() { retired = begin(t, s) })
					last = caller(context.Background())
				}
				_, _ = change(context.Background(), s.connector())
				if retired != nil {
					if err := <-retired; err != nil {
						t.Fatal(err)
					}
				}
				var want error
				if name != "stop" || ending == "connector" {
					want = task.ErrUnavailable
				}
				if last != want {
					t.Fatal(last)
				}
			})
		}
	}
}

// A read is not waited for: the end of the lifetime cuts it, and it is joined.
func TestRetireEndsTheLifetimeUnderAReadAndThenJoinsIt(t *testing.T) {
	s := served(Rights{See: true}, nil)
	ending := make(chan struct{})
	s.retire = func(ctx context.Context, join func(context.Context) bool) error {
		close(ending)
		if !join(ctx) {
			return task.ErrState
		}
		return nil
	}
	release, answered := held(t, s, s.catalogue)
	retired := retiring(t, s.Run)
	select {
	case <-ending:
	case <-time.After(5 * time.Second):
		t.Fatal("the end of the lifetime waited for a read")
	}
	pending(t, "retired without joining the read", retired)
	release()
	if err := <-retired; err != nil || <-answered != nil {
		t.Fatal(err)
	}
}

// A change that outlasts its wait leaves the end unknown, also when it returns
// after the lifetime ended, and every later Retire says the same.
func TestRetireThatOutlastsAChangeStaysUnknown(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	s.patience = 20 * time.Millisecond
	release, _ := held(t, s, s.create)
	s.retire = func(ctx context.Context, join func(context.Context) bool) error {
		release()
		if !join(ctx) {
			return task.ErrState
		}
		return nil
	}
	for range 2 {
		if err := s.Retire(context.Background()); !errors.Is(err, task.ErrUnknown) || errors.Is(err, task.ErrState) {
			t.Fatal(err)
		}
	}
}

// What is not under way needs no wait: neither an ended context nor a spent
// budget makes the end of an idle handoff unknown. On one processor nothing that
// the end starts aside runs before it looks.
func TestAnEndWithNothingUnderWayIsKnownWhateverTheContextSays(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, called := range []bool{false, true} {
		for range 50 {
			s := served(Rights{See: true, Control: true}, nil)
			if called {
				if err := s.create(); err != nil {
					t.Fatal(err)
				}
			}
			s.total = 0
			joined := false
			s.retire = func(ctx context.Context, join func(context.Context) bool) error {
				joined = ctx.Err() != nil && join(ctx)
				return nil
			}
			s.Settle(ended)
			if err := s.Retire(ended); err != nil || !joined {
				t.Fatal("after a call:", called, "told:", err, "joined:", joined)
			}
		}
	}
}

// A change under way is unknown under an ended context at once, and stays so
// though it returned before the lifetime ended.
func TestAChangeUnderWayIsUnknownToAnEndedContext(t *testing.T) {
	s := served(Rights{See: true, Control: true}, nil)
	release, answered := held(t, s, s.create)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	s.Settle(ended)
	release()
	<-answered
	for range 2 {
		if err := s.Retire(ended); !errors.Is(err, task.ErrUnknown) || s.retired.Load() != 1 {
			t.Fatal(err, s.retired.Load())
		}
	}
}

// A read is no change: whether it was joined is the answer of the end of the
// lifetime alone, which runs in its own time under an ended context too. What the
// shared lifetime then says is TestTheScratchOfACallThatWasNotJoinedIsNotCalledJoined.
func TestRetireThatCannotJoinAReadTellsWhatItsEndSaidAndStillEndsTheLifetime(t *testing.T) {
	s := served(Rights{See: true}, nil)
	s.total = 20 * time.Millisecond
	held(t, s, s.catalogue)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	s.retire = func(ctx context.Context, join func(context.Context) bool) error {
		ran = ctx.Err() == nil && !join(ctx)
		return task.ErrState
	}
	err := s.Retire(ended)
	if !errors.Is(err, task.ErrState) || errors.Is(err, task.ErrUnknown) || !ran {
		t.Fatal(err, ran)
	}
}

// working is a scratch that shows how it was released.
type working struct{ closed []store.SelectedJoins }

func (w *working) Open(context.Context) (store.SelectedScratch, error) {
	return store.SelectedScratch{}, nil
}
func (w *working) Close(_ context.Context, joins store.SelectedJoins) error {
	w.closed = append(w.closed, joins)
	return nil
}

// shutting is a lifetime that shows its one end.
type shutting struct{ shut chan struct{} }

func (s *shutting) Close(context.Context) error { close(s.shut); return nil }

// A call that Retire could not join may still use the scratch, which is then not
// released as joined.
func TestTheScratchOfACallThatWasNotJoinedIsNotCalledJoined(t *testing.T) {
	directory, lifetime := &working{}, &shutting{shut: make(chan struct{})}
	shared := profile.NewShared(directory, func() (*shutting, error) { return lifetime, nil }, context.WithTimeout)
	s := served(Rights{See: true}, nil)
	s.tasks = func() (tasks, error) { _, err := shared.Open(); return s.scripted.For, err }
	s.retire, s.total = shared.Retire, 50*time.Millisecond
	held(t, s, s.catalogue)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Retire(ended); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("a call that was not joined was not told", err)
	}
	select {
	case <-lifetime.shut:
	case <-time.After(5 * time.Second):
		t.Fatal("the lifetime did not end under it")
	}
	_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
	if directory.closed[0].ReadHandlersDrained {
		t.Fatal("the scratch of a call still under way was called joined", directory.closed)
	}
}
