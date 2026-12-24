package resume

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func (w *world) stopTaken() {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := w.service.Stop(ctx, StopCommand{}); err != nil {
		w.t.Error(err)
	}
}

func (w *world) stopAnswered() {
	w.t.Helper()
	if _, err := w.service.Stopped(context.Background(), StoppedCommand{}); err != nil {
		w.t.Error(err)
	}
}

// A Stop that wrote nothing leaves no write for the resume to see, so the run
// that was under way must still start nothing.
func TestNoRunStartsAfterAnOwnersStop(t *testing.T) {
	for name, answered := range map[string]bool{"under way": false, "answered": true} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, ready())
			w.launch(unsettled)
			// A run after the launch: the mark, over folders of an older build.
			w.write(func(d *document.Object) *document.Object { return marked(older(d)) })
			w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
				if check.Confirms == nil {
					w.stopTaken()
					if answered {
						w.stopAnswered()
					}
				}
				return w.passes(check)
			}
			w.answered()
			w.idle()
			if events := w.events(); !strings.Contains(events, "verify:written") || strings.Contains(events, "start") {
				t.Fatal(events)
			}
		})
	}
}

func TestStopCancelsTheStartAndWaitsForItsEnd(t *testing.T) {
	w := compose(t, ready())
	entered, leave := make(chan struct{}), make(chan struct{})
	w.start = func(ctx context.Context) capability.ResumeAnswer {
		close(entered)
		<-ctx.Done()
		<-leave
		return capability.ResumeAnswer{Status: capability.RecordUnknown}
	}
	launched := make(chan Outcome)
	go func() { launched <- w.launch() }()
	<-entered
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	// The start is cancelled at once, whether or not the caller waits.
	if _, err := w.service.Stop(gone, StopCommand{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	w.stopAnswered()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		w.stopTaken()
	}()
	until(t, func() bool {
		w.service.mu.lock()
		defer w.service.mu.unlock()
		return w.service.stopping > 0
	})
	select {
	case <-stopped:
		t.Fatal("Stop did not wait for the start")
	default:
	}
	close(leave)
	<-stopped
	if got := <-launched; got != Unknown {
		t.Fatal("a cancelled start that was sent stays unknown", got)
	}
}

func TestStopWaitsForTheDrainAndDoesNotInterruptIt(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running = true
	entered, leave := make(chan struct{}), make(chan struct{})
	w.stop = func() capability.ResumeAnswer {
		close(entered)
		<-leave
		return stopped
	}
	launched := make(chan Outcome)
	go func() { launched <- w.launch() }()
	<-entered
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		w.stopTaken()
		if (&hold{w, "slot"}).Held() || (&hold{w, "authority"}).Held() {
			t.Error("the holds are still taken")
		}
	}()
	until(t, func() bool {
		w.service.mu.lock()
		defer w.service.mu.unlock()
		return w.service.stopping > 0
	})
	select {
	case <-stopped:
		t.Fatal("Stop did not wait for the drain")
	default:
	}
	close(leave)
	<-stopped
	<-launched
	events := w.events()
	if !strings.Contains(events, "stop record release:slot release:authority") || strings.Contains(events, "start") {
		t.Fatal(events)
	}
}

func TestStopWaitsForNothingElse(t *testing.T) {
	w := compose(t, older(ready()))
	w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
		w.stopTaken()
		w.stopAnswered()
		return w.passes(check)
	}
	if got := w.launch(); got != VerificationRefused {
		t.Fatal(got)
	}
	w.expect("verify:other")
}

// While a Stop is under way nothing is stopped for Farol's own check either.
func TestNoDrainWhileAStopIsUnderWay(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running = true
	w.stopTaken()
	if got := w.launch(); got != Waiting {
		t.Fatal(got)
	}
	if events := w.events(); strings.Contains(events, "stop") {
		t.Fatal(events)
	}
	w.stopAnswered()
	w.idle()
	if events := w.events(); !strings.Contains(events, "stop record") {
		t.Fatal(events)
	}
}

// The owner's takeover is decided in the same step as the launch's start, so
// none slips between the last look and the start. A later run still starts.
func TestATakeoverIsDecidedWithTheLaunchStart(t *testing.T) {
	w := compose(t, ready())
	if _, err := w.service.Supersede(context.Background(), SupersedeCommand{}); err != nil {
		t.Fatal(err)
	}
	if got := w.service.start(0, true); got != StartRefused {
		t.Fatal(got)
	}
	w.expect("")
	if got := w.service.start(0, false); got != Started {
		t.Fatal(got)
	}
}

// The turn counts the Stops from its beginning, before it asks anything: one
// that is taken and answered during its first question refuses its start.
func TestAStopDuringTheFirstQuestionOfATurnRefusesItsStart(t *testing.T) {
	for name, begin := range map[string]func(*world, func()){
		"after a command": func(w *world, hook func()) {
			hook()
			w.answered()
		},
		"after a wait": func(w *world, hook func()) {
			w.taken["slot"] = true
			w.answered()
			w.taken["slot"] = false
			hook()
			w.fire()
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, ready())
			w.launch(unsettled)
			w.write(marked)
			w.state.Running = true
			begin(w, func() {
				w.reading = func() {
					w.reading = nil
					w.stopTaken()
					w.stopAnswered()
				}
			})
			w.idle()
			events := w.events()
			if !strings.Contains(events, "verify:") || strings.Contains(events, "start") {
				t.Fatal(events)
			}
		})
	}
}
