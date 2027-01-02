package resume

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func launching() capabilityport.ConnectionLaunch {
	return capabilityport.ConnectionLaunch{
		Environment:      "preview",
		BuildEnvironment: "preview",
		PreviousRunClean: true,
		Settled:          true,
	}
}

func TestARunQueuedBehindAnotherIsDroppedByClose(t *testing.T) {
	w := compose(t, ready())
	entered, leave := make(chan struct{}), make(chan struct{})
	w.start = func(ctx context.Context) capabilityport.ConnectionAnswer {
		close(entered)
		<-leave
		if ctx.Err() == nil {
			t.Error("Close did not cancel the start")
		}
		return capabilityport.ConnectionAnswer{Status: connector.RecordUnknown}
	}
	launched := make(chan outcome)
	go func() { launched <- w.launch() }()
	<-entered
	w.service.mu.Lock()
	queued := w.service.enqueue(func(uint64) outcome { t.Error("ran past Close"); return started })
	w.service.mu.Unlock()
	until(t, func() bool {
		w.service.mu.Lock()
		defer w.service.mu.Unlock()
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
	w.service.mu.Lock()
	w.service.mu.Unlock()
	select {
	case <-closed:
		t.Fatal("Close did not join the run under way")
	default:
	}
	close(leave)
	<-closed
	<-queued.done
	if first, second := <-launched, queued.outcome; first != unknown || second != skipped {
		t.Fatalf("%s %s", first, second)
	}
	w.expect("start")
}

func TestWaitingEndsWithItsCallerAndTheRunGoesOn(t *testing.T) {
	w := compose(t, older(ready()))
	entered, leave := make(chan struct{}), make(chan struct{})
	w.verify = func(_ context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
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
	if err := w.service.Idle(gone); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := w.service.Close(gone); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(leave)
}

func TestCloseEndsEveryWaitAndNoRunStartsAfterIt(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	if got := w.launch(); got != waiting || w.pending() != 1 {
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
	w.expect("")
	w.close()
}
