package resume

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func launching() LaunchCommand {
	return LaunchCommand{Environment: "preview", BuildEnvironment: "preview", PreviousRunClean: true, Settled: true}
}

// The queued run is one that would start the connector if it ran.
func TestARunQueuedBehindAnotherIsDroppedByClose(t *testing.T) {
	w := compose(t, ready())
	command := drained(w)
	entered, leave := make(chan struct{}), make(chan struct{})
	w.start = func(ctx context.Context) capability.ResumeAnswer {
		close(entered)
		<-leave
		if ctx.Err() == nil {
			t.Error("Close did not cancel the start")
		}
		return capability.ResumeAnswer{Status: connector.RecordUnknown}
	}
	launched := make(chan Outcome)
	go func() { launched <- w.launch() }()
	<-entered
	queued := make(chan Outcome)
	go func() { queued <- w.calledOff(command) }()
	until(t, func() bool {
		w.service.mu.lock()
		defer w.service.mu.unlock()
		return len(w.service.queue) == 1
	})
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		w.close()
	}()
	// A context is done before its children are cancelled, and the start runs
	// under a child: Close cancels under mu, so taking it waits for the rest.
	<-w.service.ctx.Done()
	w.service.mu.lock()
	w.service.mu.unlock()
	select {
	case <-closed:
		t.Fatal("Close did not join the run under way")
	default:
	}
	close(leave)
	<-closed
	if first, second := <-launched, <-queued; first != Unknown || second != Skipped {
		t.Fatalf("%s %s", first, second)
	}
	w.expect("start")
}

func TestWaitingEndsWithItsCallerAndTheRunGoesOn(t *testing.T) {
	w := compose(t, older(ready()))
	entered, leave := make(chan struct{}), make(chan struct{})
	w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
		if check.WorkspaceID == "other" {
			close(entered)
			<-leave
		}
		return w.passes(check)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.service.Launch(gone, launching()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-entered
	if _, err := w.service.Idle(gone, IdleQuery{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := w.service.CalledOff(gone, CalledOffCommand{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := w.service.Close(gone, CloseCommand{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(leave)
}

func TestCloseEndsEveryWaitAndNoRunStartsAfterIt(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	if got := w.launch(); got != Waiting || w.pending() != 1 {
		t.Fatalf("%s, %d waits", got, w.pending())
	}
	w.events()
	w.close()
	if w.pending() != 0 {
		t.Fatal("a wait survived Close")
	}
	w.expect("cancel-wait")
	w.set(func() { w.taken["slot"] = false })
	w.answered()
	if got := w.calledOff(CalledOffCommand{WasRunning: true, Before: ready(), Stopped: ready()}); got != Skipped {
		t.Fatal(got)
	}
	w.expect("")
	w.close()
}
