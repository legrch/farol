package resume

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

func TestARunningConnectorIsStoppedUnderBothHoldsAndRecorded(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running = true
	if got := w.launch(); got != Started {
		t.Fatal(got)
	}
	w.expect("measure hold:authority hold:slot stop record release:slot release:authority verify:other/own changed start")
}

func TestAnUnconfirmedStopRecordsNothingAndIsNotRepeated(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running = true
	w.stop = func() error { return errors.New("NOT_CONFIRMED") }
	if got := w.launch(); got != CheckFailed || w.view() != connector.StopUnconfirmed {
		t.Fatal(got, w.view())
	}
	w.expect("measure hold:authority hold:slot stop release:slot release:authority changed")
	w.answered()
	w.expect("")
	if w.pending() != 0 || w.document().Text("connectors.secureMcp.runtime.state") != "ready" {
		t.Fatal("repeated or recorded")
	}
}

func TestAnUnsavedRecordIsAFailedAttemptAndNotAStopToRepeat(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running, w.recorded = true, capability.RecordUnknown
	if got := w.launch(); got != CheckFailed || w.view() != connector.CheckingFolder {
		t.Fatal(got, w.view())
	}
	w.fire()
	events := w.events()
	if strings.Count(events, "stop") != 1 || strings.Contains(events, "verify") || w.view() != connector.WaitingFolder {
		t.Fatal(events, w.view())
	}
}

// A connector that is not running but left an effect open was never confirmed
// stopped, so nothing says that it was drained.
func TestAGoneConnectorWithAnOpenEffectIsNotRecordedDrained(t *testing.T) {
	w := compose(t, marked(ready()))
	w.inode = "99"
	// The effect turns out open only once the run holds the slot.
	w.service.deps.Slot = after{w}
	if got := w.launch(); got != CheckFailed || w.view() != connector.StopUnconfirmed {
		t.Fatal(got, w.view())
	}
	if events := w.events(); strings.Contains(events, "record") || strings.Contains(events, "withdraw") {
		t.Fatal(events)
	}
}

// after takes the slot and leaves the effect open.
type after struct{ w *world }

func (a after) Held() bool { return false }

func (a after) Hold() (func(), bool) {
	a.w.set(func() { a.w.state.Unresolved = true })
	return func() {}, true
}

func TestAHoldThatIsRefusedStopsNothing(t *testing.T) {
	for _, name := range []string{"authority", "slot"} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.state.Running = true
			// Free when it is looked at, taken when it is asked for.
			w.service.deps.Authority, w.service.deps.Slot = lost{w, "authority", name}, lost{w, "slot", name}
			if got := w.launch(); got != Waiting {
				t.Fatal(got)
			}
			if events := w.events(); strings.Contains(events, "stop") || strings.Contains(events, "record") {
				t.Fatal(events)
			}
		})
	}
}

type lost struct {
	w             *world
	name, refused string
}

func (l lost) Held() bool { return false }

func (l lost) Hold() (func(), bool) {
	if l.name == l.refused {
		return nil, false
	}
	return (&hold{l.w, l.name}).Hold()
}

// Quit or Close that arrives while the connector stops: the stop and its record
// are finished, and no check follows.
func TestQuitDuringTheDrainSendsNoCheck(t *testing.T) {
	for _, name := range []string{"Quit", "Close"} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.state.Running = true
			closed := make(chan struct{})
			w.stop = func() error {
				if name == "Quit" {
					w.set(func() { w.facts.Closed = true })
					close(closed)
					return nil
				}
				go func() {
					defer close(closed)
					w.close()
				}()
				<-w.service.ctx.Done()
				return nil
			}
			if got := w.launch(); got != Skipped {
				t.Fatal(got)
			}
			<-closed
			w.expect("measure hold:authority hold:slot stop record release:slot release:authority")
		})
	}
}
