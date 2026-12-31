package handoff

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	lifetimecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/lifetime"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestRetireWaitsForAChangeUnderWayAndTakesNoMore(t *testing.T) {
	s := served(controlling)
	release := held(t, s.Capability, true)
	retired := retiring(t, s.Capability)
	if _, err := s.Enter(false); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	pending(t, "retired over a change under way", retired)
	if s.retired.Load() != 0 {
		t.Fatal("the lifetime ended under a change")
	}
	// A second caller waits for the first and is told the same.
	again := retiring(t, s.Capability)
	pending(t, "a second end did not wait", again)
	release()
	if err := <-retired; err != nil || <-again != nil || s.retired.Load() != 1 {
		t.Fatal(err, s.retired.Load())
	}
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal("the lifetime was ended twice", err, s.retired.Load())
	}
}

// A read is not waited for: the end of the lifetime cuts it, and it is joined.
func TestRetireEndsTheLifetimeUnderAReadAndThenJoinsIt(t *testing.T) {
	s := served(task.HandoffRights{See: true})
	ending := make(chan struct{})
	s.retire = func(ctx context.Context, join func(context.Context) bool) error {
		close(ending)
		if !join(ctx) {
			return task.ErrState
		}
		return nil
	}
	release := held(t, s.Capability, false)
	retired := retiring(t, s.Capability)
	select {
	case <-ending:
	case <-time.After(5 * time.Second):
		t.Fatal("the end of the lifetime waited for a read")
	}
	pending(t, "retired without joining the read", retired)
	release()
	if err := <-retired; err != nil {
		t.Fatal(err)
	}
}

// A change that outlasts its wait leaves the end unknown, also when it returns
// after the lifetime ended, and every later Retire says the same.
func TestRetireThatOutlastsAChangeStaysUnknown(t *testing.T) {
	s := served(controlling)
	s.patience = 20 * time.Millisecond
	release := held(t, s.Capability, true)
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
			s := served(controlling)
			if called {
				held(t, s.Capability, true)()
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

// A read is no change: whether it was joined is the answer of the end of the
// lifetime alone, which runs in its own time under an ended context too. What the
// shared lifetime then says is TestTheScratchOfACallThatWasNotJoinedIsNotCalledJoined.
func TestRetireThatCannotJoinAReadTellsWhatItsEndSaidAndStillEndsTheLifetime(t *testing.T) {
	s := served(task.HandoffRights{See: true})
	s.total = 20 * time.Millisecond
	held(t, s.Capability, false)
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
type working struct{ closed []store.ScratchJoins }

func (w *working) Open(context.Context) (store.Scratch, error) {
	return store.Scratch{}, nil
}

func (w *working) Close(_ context.Context, joins store.ScratchJoins) error {
	w.closed = append(w.closed, joins)
	return nil
}

// shutting is a lifetime that shows its one end.
type shutting struct {
	capability.Profile
	shut chan struct{}
}

func (s *shutting) Close(context.Context) error { close(s.shut); return nil }

// A call that Retire could not join may still use the scratch, which is then not
// released as joined.
func TestTheScratchOfACallThatWasNotJoinedIsNotCalledJoined(t *testing.T) {
	directory, lifetime := &working{}, &shutting{shut: make(chan struct{})}
	shared := lifetimecap.New(directory, func() (capability.Profile, error) { return lifetime, nil }, context.WithTimeout, time.Now)
	s := served(task.HandoffRights{See: true})
	s.parts = func() (*capability.HandoffParts, error) {
		if _, err := shared.Open(); err != nil {
			return nil, err
		}
		_, err := shared.Scratch(context.Background())
		return &capability.HandoffParts{}, err
	}
	s.retire, s.total = shared.Retire, 50*time.Millisecond
	held(t, s.Capability, false)
	if _, err := s.Open(); err != nil {
		t.Fatal(err)
	}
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
	if len(directory.closed) != 1 || directory.closed[0].CallsReturned {
		t.Fatal("the scratch of a call still under way was called joined", directory.closed)
	}
}
