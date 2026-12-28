//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// unread is a lifetime whose markers cannot be read.
type unread struct{ *Service }

func (unread) Observe(context.Context, ObserveQuery) (*ObserveResult, error) { return nil, errDisk }

// looks tells of every finished look at the lifetime.
type looks struct {
	*Service
	done chan struct{}
}

func (l looks) Observe(ctx context.Context, q ObserveQuery) (*ObserveResult, error) {
	defer func() { l.done <- struct{}{} }()
	return l.Service.Observe(ctx, q)
}

// looking tells the test of the looks of this connection from here on.
func (m membership) looking() chan struct{} {
	done := make(chan struct{}, 64)
	m.lifetime = looks{m.owner, done}
	return done
}

func (m membership) looked(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody looked for a Stop")
	}
}

type watched struct {
	*WatchResult
	err error
}

func (m membership) watching(within context.Context) <-chan watched {
	answered := make(chan watched, 1)
	go func() {
		result, err := m.Watch(within, WatchQuery{})
		answered <- watched{result, err}
	}()
	return answered
}

// fire delivers the i-th timer once it was asked for.
func (m membership) fire(t *testing.T, i int) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); !m.timers.Fire(i, time.Time{}); time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the timer was not asked for", i)
		}
	}
}

func TestAWaitingReadIsBounded(t *testing.T) {
	m := joined(t)
	waiting := m.watching(ctx)
	m.fire(t, 1)
	m.fire(t, 0)
	if got := <-waiting; got.err != nil || got.Stopping {
		t.Fatal(got)
	}
	if asked := m.timers.Durations(); !slices.Equal(asked, []time.Duration{5 * time.Second, 250 * time.Millisecond}) {
		t.Fatal(asked)
	}
	if !m.timers.Stopped(0) || !m.timers.Stopped(1) {
		t.Fatal("a timer outlived the read")
	}
	m.Patience = time.Minute
	stop(t, m.owner)
	if got := <-m.watching(ctx); got.err != nil || !got.Stopping {
		t.Fatal(got)
	}
	if asked := m.timers.Durations(); asked[2] != time.Minute {
		t.Fatal(asked)
	}
}

func TestAStopAnswersAWaitingRead(t *testing.T) {
	m := joined(t)
	waiting := m.watching(ctx)
	stop(t, m.owner)
	if got := <-waiting; got.err != nil || !got.Stopping {
		t.Fatal(got)
	}
	// That of another owner is found by the next look.
	m = joined(t)
	done := m.looking()
	waiting = m.watching(ctx)
	m.looked(t, done)
	stop(t, m.other(t))
	m.fire(t, 1)
	if got := <-waiting; got.err != nil || !got.Stopping {
		t.Fatal(got)
	}
}

// No answer of a read that did not find out says that there is no Stop.
func TestAWaitingReadThatFindsNothingOutFails(t *testing.T) {
	m := joined(t)
	gone, leave := context.WithCancel(ctx)
	leave()
	if got := <-m.watching(gone); got.WatchResult != nil || failure.Of(got.err) != failure.Refused || !errors.Is(got.err, context.Canceled) {
		t.Fatal(got)
	}
	m.lifetime = unread{m.owner}
	if got := <-m.watching(ctx); got.WatchResult != nil || !errors.Is(got.err, errDisk) {
		t.Fatal(got)
	}
}
