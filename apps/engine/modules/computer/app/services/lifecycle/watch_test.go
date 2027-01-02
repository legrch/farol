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

type watched struct {
	*WatchStopResult
	err error
}

func (m membership) watching(within context.Context) <-chan watched {
	answered := make(chan watched, 1)
	go func() {
		result, err := m.WatchStop(within)
		answered <- watched{result, err}
	}()
	return answered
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
	m.deps.Patience = time.Minute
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
	if got := <-m.watching(gone); got.WatchStopResult != nil || failure.Of(got.err) != failure.Refused || !errors.Is(got.err, context.Canceled) {
		t.Fatal(got)
	}
	m.deps.Root = unread{m.owner}
	if got := <-m.watching(ctx); got.WatchStopResult != nil || !errors.Is(got.err, errDisk) {
		t.Fatal(got)
	}
}
