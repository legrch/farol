package updater

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"sync"
	"testing"
	"time"
)

// begin refuses an ended scope, a retained uncertainty and a second
// consumption; end joins every already-entered call before it returns.
func TestStateBeginsEndsAndJoins(t *testing.T) {
	s := testState(state{})
	if err := s.begin(true); err != nil {
		t.Fatal(err)
	}
	if err := s.begin(true); err == nil || uncertainOf(t, err) {
		t.Fatal("second consumption accepted", err)
	}
	if err := s.begin(false); err != nil {
		t.Fatal("a non-consuming call refused", err)
	}
	ended := make(chan struct{})
	go func() { s.end(); close(ended) }()
	select {
	case <-ended:
		t.Fatal("end returned before the entered calls")
	case <-time.After(20 * time.Millisecond):
	}
	s.done()
	select {
	case <-ended:
		t.Fatal("end returned before the last entered call")
	case <-time.After(20 * time.Millisecond):
	}
	s.done()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("end never joined")
	}
	if err := s.begin(false); err == nil {
		t.Fatal("an ended scope accepted a call")
	}
	cause := errors.New("private")
	u := testState(state{})
	u.retainUnknown(cause)
	u.retainUnknown(nil)
	if err := u.begin(false); !errors.Is(err, cause) || !uncertainOf(t, err) {
		t.Fatal("retained uncertainty lost", err)
	}
	if err := u.unknown(); !errors.Is(err, cause) || !uncertainOf(t, err) {
		t.Fatal("unknown lost", err)
	}
	// end with no entered call returns at once, also when repeated.
	idle := testState(state{})
	idle.end()
	idle.end()
}

// Concurrent entered calls are all joined by end.
func TestStateEndJoinsConcurrentCalls(t *testing.T) {
	s := testState(state{})
	var wg sync.WaitGroup
	release := make(chan struct{})
	for i := 0; i < 8; i++ {
		if err := s.begin(false); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() { defer wg.Done(); <-release; s.done() }()
	}
	ended := make(chan struct{})
	go func() { s.end(); close(ended) }()
	close(release)
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("end never joined")
	}
	wg.Wait()
}

func TestHelperWithoutStateRefuses(t *testing.T) {
	var h helper
	if err := h.unknown(); err == nil || !uncertainOf(t, err) {
		t.Fatal("a stateless helper is not unknown")
	}
	h.retainUnknown(errors.New("x")) // Must not panic.
	if err := h.reverify(context.Background(), release.HelperRequest{}); err == nil || uncertainOf(t, err) {
		t.Fatal("a stateless reverify accepted", err)
	}
	if err := h.withFiles(context.Background(), nil); err == nil {
		t.Fatal("a stateless borrow accepted")
	}
	if _, err := h.execute(context.Background()); err == nil {
		t.Fatal("a stateless execute accepted")
	}
	logTo(nil, "phase", "code") // Must not panic.
}

func uncertainOf(t *testing.T, err error) bool {
	t.Helper()
	var f *updaterdomain.Failure
	if !errors.As(err, &f) {
		t.Fatalf("not an updater failure: %#v", err)
	}
	return f.Uncertain()
}

// boundClock is a clock of which bound reads only Now.
type boundClock struct {
	client.UpdaterClock
	now func() time.Time
}

func (c boundClock) Now() time.Time { return c.now() }

type deadlineContext struct {
	context.Context
	deadline time.Time
}

func (c deadlineContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestUpdaterBoundEnforcesTheFixedBound(t *testing.T) {
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	ctx := context.Background()
	if err := bound(boundClock{now: clock}, ctx, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	//nolint:staticcheck // A nil context is the refused input.
	if err := bound(boundClock{now: clock}, nil, now.Add(time.Second)); err == nil || updaterUncertain(t, err) {
		t.Fatalf("nil context %v", err)
	}
	if err := bound(boundClock{now: clock}, ctx, time.Time{}); err == nil || updaterUncertain(t, err) {
		t.Fatalf("zero bound %v", err)
	}
	if err := bound(boundClock{now: clock}, ctx, now); !errors.Is(err, context.DeadlineExceeded) || updaterUncertain(t, err) {
		t.Fatalf("elapsed bound %v", err)
	}
	// A context deadline that already passed is late even when its timer lags.
	if err := bound(boundClock{now: clock}, deadlineContext{ctx, now}, now.Add(time.Second)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lagging deadline %v", err)
	}
	canceled, cancel := context.WithCancelCause(ctx)
	cause := errors.New("private cause")
	cancel(cause)
	if err := bound(boundClock{now: clock}, canceled, now.Add(time.Second)); !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || !updaterUncertain(t, err) {
		t.Fatalf("canceled %v", err)
	}
	calls := 0
	_ = bound(boundClock{now: func() time.Time { calls++; return now }}, deadlineContext{ctx, now.Add(time.Hour)}, now.Add(time.Second))
	if calls != 2 {
		t.Fatalf("the bound and the deadline each read the clock: %d reads", calls)
	}
}
