package audit

import (
	"context"
	"testing"
	"time"
)

func TestTheWorkEndsWithItsLifetime(t *testing.T) {
	lifetime, end := context.WithCancel(context.Background())
	runner := Run(lifetime, composed(&memory{}))
	end()
	if !runner.Stop(context.Background()) || !runner.Stop(context.Background()) {
		t.Fatal("still running")
	}
	if Run(context.Background(), composed(nil)) != nil {
		t.Fatal("work without a log")
	}
	var absent *Runner
	if !absent.Stop(context.Background()) {
		t.Fatal("nothing to stop")
	}
}

func TestStopLetsTheTurnInProgressFinishWithinItsBound(t *testing.T) {
	for _, outlasts := range []bool{false, true} {
		entered, release := make(chan context.Context), make(chan struct{})
		runner := start(context.Background(), time.Millisecond, func(ctx context.Context) {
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
		turn := <-entered
		bound, cancel := context.WithCancel(context.Background())
		stopped := make(chan bool)
		go func() { stopped <- runner.Stop(bound) }()
		<-runner.asked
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
		<-runner.done
		cancel()
	}
}
