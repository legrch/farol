package audit

import (
	"context"
	"testing"

	"github.com/legrch/farol/pkg/fake"
)

func TestTheWorkEndsWithItsLifetime(t *testing.T) {
	lifetime, end := context.WithCancel(context.Background())
	timers := &fake.Timers{}
	work := run(lifetime, timers, func(context.Context) { t.Error("a turn without a tick") })
	end()
	if !work.stop(context.Background()) || !work.stop(context.Background()) || !timers.Stopped(0) {
		t.Fatal("still running")
	}
	var absent *runner
	if !absent.stop(context.Background()) {
		t.Fatal("nothing to stop")
	}
}

func TestStopLetsTheTurnInProgressFinishWithinItsBound(t *testing.T) {
	for _, outlasts := range []bool{false, true} {
		entered, release := make(chan context.Context), make(chan struct{})
		timers := &fake.Timers{}
		work := run(context.Background(), timers, func(ctx context.Context) {
			select {
			case entered <- ctx:
			case <-ctx.Done():
				return
			}
			select {
			case <-release:
			case <-ctx.Done():
			}
		})
		expire(t, timers, tick, 1)
		turn := <-entered
		bound, cancel := context.WithCancel(context.Background())
		stopped := make(chan bool)
		go func() { stopped <- work.stop(bound) }()
		<-work.asked
		if turn.Err() != nil {
			t.Fatal("the turn in progress was cancelled")
		}
		if outlasts {
			cancel()
		} else {
			close(release)
		}
		if <-stopped == outlasts {
			t.Fatal("outlasts", outlasts)
		}
		if outlasts {
			<-turn.Done()
		}
		<-work.done
		cancel()
	}
}
