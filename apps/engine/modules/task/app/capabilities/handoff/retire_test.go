package handoff

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	lifetimecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/lifetime"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	systemclock "github.com/legrch/farol/pkg/clock"
)

func TestRetireWaitsForAChangeUnderWayAndTakesNoMore(t *testing.T) {
	s := served(controlling)
	release := held(t, s.Capability, true)
	retired := retiring(t, s.Capability)
	if _, err := s.Enter(false); err != domain.ErrUnavailable {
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
	s.lifetime = retireLifetime(func(ctx context.Context, join func(context.Context) bool) error {
		close(ending)
		if !join(ctx) {
			return domain.ErrState
		}
		return nil
	})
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
	s.lifetime = retireLifetime(func(ctx context.Context, join func(context.Context) bool) error {
		release()
		if !join(ctx) {
			return domain.ErrState
		}
		return nil
	})
	for range 2 {
		if err := s.Retire(context.Background()); !errors.Is(err, domain.ErrUnknown) || errors.Is(err, domain.ErrState) {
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
			s.lifetime = retireLifetime(func(ctx context.Context, join func(context.Context) bool) error {
				joined = ctx.Err() != nil && join(ctx)
				return nil
			})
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
	s.lifetime = retireLifetime(func(ctx context.Context, join func(context.Context) bool) error {
		ran = ctx.Err() == nil && !join(ctx)
		return domain.ErrState
	})
	err := s.Retire(ended)
	if !errors.Is(err, domain.ErrState) || errors.Is(err, domain.ErrUnknown) || !ran {
		t.Fatal(err, ran)
	}
}

// working is a scratch that shows how it was released.
type working struct {
	closed []repoport.ScratchJoins
}

func (w *working) Open(context.Context) (repoport.Scratch, error) {
	return repoport.Scratch{}, nil
}

func (w *working) Close(_ context.Context, joins repoport.ScratchJoins) error {
	w.closed = append(w.closed, joins)
	return nil
}

// shutting is a lifetime that shows its one end.
type shutting struct {
	capabilityport.Profile
	shut chan struct{}
}

func (s *shutting) Close(context.Context) error { close(s.shut); return nil }

// A call that Retire could not join may still use the scratch, which is then not
// released as joined.
func TestTheScratchOfACallThatWasNotJoinedIsNotCalledJoined(t *testing.T) {
	directory, span := &working{}, &shutting{shut: make(chan struct{})}
	shared := lifetimecap.New(directory, func() (capabilityport.Profile, error) { return span, nil }, systemclock.System{}, time.Now)
	s := served(task.HandoffRights{See: true})
	s.parts = func() (*capabilityport.HandoffParts, error) {
		if _, err := shared.Open(); err != nil {
			return nil, err
		}
		_, err := shared.Scratch(context.Background())
		return &capabilityport.HandoffParts{}, err
	}
	s.lifetime, s.total = shared, 50*time.Millisecond
	held(t, s.Capability, false)
	if _, err := s.Open(); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Retire(ended); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal("a call that was not joined was not told", err)
	}
	select {
	case <-span.shut:
	case <-time.After(5 * time.Second):
		t.Fatal("the lifetime did not end under it")
	}
	if len(directory.closed) != 1 || directory.closed[0].CallsReturned {
		t.Fatal("the scratch of a call still under way was called joined", directory.closed)
	}
}

// drained is the context that the bound of the agents' side made.
type drained struct{}

// ordered is a run whose steps record their order, the context of each and fail
// each with its own error.
type ordered struct {
	Deps
	seen      []string
	bound     time.Duration
	cancelled bool
	lost      map[string]error
}

func ordering() *ordered {
	o := &ordered{
		Deps: parts(),
		lost: map[string]error{},
	}
	o.Deadlines = retireTimeout(func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		o.bound = d
		return context.WithValue(ctx, drained{}, true), func() { o.cancelled = true }
	})
	step := func(name string) Step {
		o.lost[name] = errors.New(name)
		return func(ctx context.Context) error {
			if ctx.Value(drained{}) == nil {
				name += " unbounded"
			}
			o.seen = append(o.seen, name)
			return o.lost[strings.Fields(name)[0]]
		}
	}
	o.Agents, o.Daemon, o.Discovery = step("agents"), step("daemon"), step("discovery")
	span := step("lifetime")
	o.Lifetime = retireLifetime(func(ctx context.Context, join func(context.Context) bool) error {
		if ctx.Value(drained{}) == nil {
			ctx = context.WithValue(ctx, drained{}, true)
		} else {
			o.seen = append(o.seen, "lifetime under the drain")
		}
		join(ctx)
		return span(ctx)
	})
	return o
}

// The agents' side ends before the lifetime, each step within the one bound of 2
// seconds, and every failure is told while the next step still runs.
func TestRetireEndsTheAgentsInOrderWithinTheirBoundAndThenTheLifetime(t *testing.T) {
	o := ordering()
	err := New(o.Deps).Retire(context.Background())
	if want := []string{"agents", "daemon", "discovery", "lifetime"}; !slices.Equal(o.seen, want) {
		t.Fatal("order", o.seen)
	}
	if o.bound != 2*time.Second || !o.cancelled {
		t.Fatal("bound", o.bound, o.cancelled)
	}
	for name, lost := range o.lost {
		if !errors.Is(err, lost) {
			t.Fatal("not told", name, err)
		}
	}
}

func TestRetireFailsAtAStepThatWasNotGivenAndRunsTheOthers(t *testing.T) {
	for name, without := range map[string]func(*Deps){
		"agents":    func(d *Deps) { d.Agents = nil },
		"daemon":    func(d *Deps) { d.Daemon = nil },
		"discovery": func(d *Deps) { d.Discovery = nil },
		"lifetime":  func(d *Deps) { d.Lifetime = nil },
	} {
		o := ordering()
		without(&o.Deps)
		err := New(o.Deps).Retire(context.Background())
		if !errors.Is(err, errUnnamed) || len(o.seen) != 3 {
			t.Fatal(name, err, o.seen)
		}
	}
}

// Steps that outlast the bound are given up, and the lifetime is still ended under
// a context that has not run out.
func TestRetireGivesUpTheAgentsAtTheirBoundAndStillEndsTheLifetime(t *testing.T) {
	d := parts()
	d.Deadlines = retireTimeout(func(ctx context.Context, _ time.Duration) (context.Context, context.CancelFunc) {
		return context.WithTimeout(ctx, 20*time.Millisecond)
	})
	d.Discovery = func(ctx context.Context) error {
		<-ctx.Done()
		return domain.ErrUnknown
	}
	ran := false
	d.Lifetime = retireLifetime(func(ctx context.Context, _ func(context.Context) bool) error {
		ran = ctx.Err() == nil
		return nil
	})
	if err := New(d).Retire(context.Background()); !errors.Is(err, domain.ErrUnknown) || !ran {
		t.Fatal(err, ran)
	}
}

type retireTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

func (f retireTimeout) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, limit)
}

func (retireTimeout) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}

type retireLifetime func(context.Context, func(context.Context) bool) error

func (f retireLifetime) Retire(ctx context.Context, join func(context.Context) bool) error {
	return f(ctx, join)
}
