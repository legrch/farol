package resume

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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

// told ends an owner's Stop and says what the settings took of it.
func (w *world) told(record capability.StopRecord) {
	w.t.Helper()
	w.stopTaken()
	if _, err := w.service.Stopped(context.Background(), StoppedCommand{Record: record}); err != nil {
		w.t.Error(err)
	}
	w.idle()
}

func (w *world) superseded() {
	w.t.Helper()
	if _, err := w.service.Supersede(context.Background(), SupersedeCommand{}); err != nil {
		w.t.Error(err)
	}
}

func (w *world) started(ctx context.Context) {
	w.t.Helper()
	if _, err := w.service.Started(ctx, StartedCommand{}); err != nil {
		w.t.Error(err)
	}
}

// The settings still name the connection as given back after a Stop which they
// did not take. Every start of Farol's own is held, also one decided since, until
// the owner connects or a Stop of his is saved.
func TestAStopThatWasNotSavedHoldsEveryStart(t *testing.T) {
	gone, cancel := context.WithCancelCause(context.Background())
	cancel(capability.ErrDisconnected)
	updated, end := context.WithCancel(context.Background())
	end()
	for name, row := range map[string]struct {
		since  func(*world)
		starts bool
	}{
		"held":                       {func(*world) {}, false},
		"an update's Stop":           {func(w *world) { w.told(0) }, false},
		"a refused Stop":             {func(w *world) { w.told(capability.StopRefused) }, false},
		"a start he withdrew":        {func(w *world) { w.started(gone) }, false},
		"a start of the folder flow": {func(w *world) { w.changed(); w.givesBack() }, false},
		"a start an update ended":    {func(w *world) { w.started(updated) }, true},
		"a command of the owner":     {func(w *world) { w.superseded() }, false},
		"the owner connects":         {func(w *world) { w.started(context.Background()) }, true},
		"the record was made":        {func(w *world) { w.told(capability.StopSaved) }, true},
		"the next was not either":    {func(w *world) { w.told(capability.StopSaved); w.told(capability.StopUnsaved) }, false},
	} {
		for path, gives := range map[string]func(*world){
			"a folder check": func(w *world) { w.write(marked); w.answered() },
			"a called-off update": func(w *world) {
				w.calledOff(drained(w))
			},
		} {
			t.Run(name+"/"+path, func(t *testing.T) {
				w := compose(t, ready())
				w.launch(unsettled)
				w.told(capability.StopUnsaved)
				row.since(w)
				w.events()
				gives(w)
				if events := w.events(); strings.Contains(events, "start") != row.starts || w.State().Running != row.starts {
					t.Fatal(events)
				}
				if w.document().Flag("setup.computer.outcomeUnknown") || w.restoring() {
					t.Fatal("the lost edit is not settled, or the window says that Farol connects")
				}
			})
		}
	}
}

// The window does not say that Farol connects again while a check goes on under
// the hold.
func TestAHeldConnectionIsNotSaidToComeBack(t *testing.T) {
	w := compose(t, ready())
	w.launch(unsettled)
	w.told(capability.StopUnsaved)
	w.set(func() { w.taken["slot"] = true })
	w.write(marked)
	w.answered()
	if w.view() != connector.WaitingFolder || w.restoring() {
		t.Fatal(w.view(), w.restoring())
	}
}

func (w *world) changed() {
	w.t.Helper()
	if _, err := w.service.Ended(context.Background(), EndedCommand{}); err != nil {
		w.t.Error(err)
	}
}

func (w *world) givesBack() connector.Refusal {
	w.t.Helper()
	got, err := w.service.GivesBack(context.Background(), GivesBackCommand{})
	if err != nil {
		w.t.Fatal(err)
	}
	return got.Refusal
}

// One start of the folder flow for each connector that a change ended, and none
// after a Stop of the owner until he connects.
func TestOnlyWhatAChangeEndedIsGivenBackToTheFolderFlow(t *testing.T) {
	gone, cancel := context.WithCancelCause(context.Background())
	cancel(capability.ErrDisconnected)
	const none, his = connector.RefusedStart, connector.RefusedDisconnected
	for name, row := range map[string]struct {
		before func(*world)
		want   connector.Refusal
	}{
		"nothing ended":               {func(*world) {}, none},
		"a change":                    {func(w *world) { w.changed() }, ""},
		"used up":                     {func(w *world) { w.changed(); w.givesBack() }, none},
		"a second change":             {func(w *world) { w.changed(); w.givesBack(); w.changed() }, ""},
		"his Stop after it, saved":    {func(w *world) { w.changed(); w.told(capability.StopSaved) }, his},
		"his Stop after it, unsaved":  {func(w *world) { w.changed(); w.told(capability.StopUnsaved) }, his},
		"his Stop after it, refused":  {func(w *world) { w.changed(); w.told(capability.StopRefused) }, his},
		"his Stop before it":          {func(w *world) { w.told(capability.StopSaved); w.changed() }, his},
		"a Stop that is not his":      {func(w *world) { w.changed(); w.told(0) }, ""},
		"a Stop under way":            {func(w *world) { w.changed(); w.stopTaken() }, none},
		"he connected":                {func(w *world) { w.changed(); w.started(context.Background()) }, none},
		"he connected, then a change": {func(w *world) { w.told(capability.StopSaved); w.started(context.Background()); w.changed() }, ""},
		"a Connect that he withdrew":  {func(w *world) { w.told(capability.StopSaved); w.started(gone); w.changed() }, his},
		"Quit":                        {func(w *world) { w.changed(); _, _ = w.service.Close(context.Background(), CloseCommand{}) }, none},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, ready())
			row.before(w)
			if got := w.givesBack(); got != row.want {
				t.Fatalf("%q, want %q", got, row.want)
			}
		})
	}
}
