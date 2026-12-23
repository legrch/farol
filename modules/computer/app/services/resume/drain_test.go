package resume

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
)

func TestARunningConnectorIsStoppedUnderBothHoldsAndRecorded(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running = true
	if got := w.launch(); got != Started {
		t.Fatal(got)
	}
	w.expect("measure hold:authority hold:slot stop record release:slot release:authority verify:other/own changed start")
	w.wrote("You connection.stop pending", `connection.stop "" false`)
}

func TestAnUnconfirmedStopRecordsNothingAndIsNotRepeated(t *testing.T) {
	for name, answer := range map[string]capability.ResumeAnswer{
		"unknown":                 {Status: capability.RecordUnknown},
		"done and not successful": {Status: capability.RecordDone, Code: "CONNECTOR_STOP_UNCONFIRMED"},
		"no class":                {},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.state.Running = true
			w.stop = func() capability.ResumeAnswer { return answer }
			if got := w.launch(); got != CheckFailed || w.view() != connector.StopUnconfirmed {
				t.Fatal(got, w.view())
			}
			w.expect("measure hold:authority hold:slot stop release:slot release:authority changed")
			w.answered()
			w.expect("")
			if w.pending() != 0 || w.document().Text("connectors.secureMcp.runtime.state") != "ready" {
				t.Fatal("repeated or recorded")
			}
		})
	}
}

// A refused drain sent nothing, as over a pending original stop: Farol waits,
// and the next look goes on once nothing refuses it.
func TestARefusedDrainIsAWaitAndNotAnUnconfirmedStop(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running = true
	pending := true
	w.stop = func() capability.ResumeAnswer {
		if pending {
			return capability.ResumeAnswer{Status: capability.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"}
		}
		return stopped
	}
	if got := w.launch(); got != Waiting || w.view() != connector.WaitingFolder {
		t.Fatal(got, w.view())
	}
	w.expect("measure hold:authority hold:slot stop release:slot release:authority wait changed")
	if w.pending() != 1 || !w.state.Running || w.document().Text("connectors.secureMcp.runtime.state") != "ready" {
		t.Fatal("not waiting, stopped or recorded")
	}
	pending = false
	w.fire()
	if events := w.events(); !strings.Contains(events, "stop record") || !strings.Contains(events, "verify:other/own changed start") {
		t.Fatal(events)
	}
}

func TestARefusedRecordIsAFailedAttemptAndNotAStopToRepeat(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running, w.recorded = true, capability.RecordRefused
	if got := w.launch(); got != CheckFailed || w.view() != connector.CheckingFolder {
		t.Fatal(got, w.view())
	}
	w.fire()
	events := w.events()
	if strings.Count(events, "stop") != 1 || strings.Contains(events, "verify") || w.view() != connector.WaitingFolder {
		t.Fatal(events, w.view())
	}
}

// A configuration request under way is no fact a drain reads, yet the quiet
// refuses over it: nothing is stopped and no row is written.
func TestARefusedQuietStopsNothing(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running, w.configuring = true, true
	if got := w.launch(); got != Waiting {
		t.Fatal(got)
	}
	if events := w.events(); strings.Contains(events, "stop") || strings.Contains(events, "record") {
		t.Fatal(events)
	}
	w.wrote()
	w.set(func() { w.configuring = false })
	w.fire()
	if events := w.events(); !strings.Contains(events, "stop record") {
		t.Fatal(events)
	}
}

// Tasks and edits stay off from before the stop until its record is written.
func TestTheQuietStandsOverTheStopAndItsRecord(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running = true
	var seen []int
	stands := func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		seen = append(seen, w.standing)
	}
	w.stop = func() capability.ResumeAnswer { stands(); return stopped }
	w.drained = stands
	w.launch()
	if !slices.Equal(seen, []int{1, 1}) || w.standing != 0 {
		t.Fatal(seen, w.standing)
	}
}

// The row of a drain's stop says what the stop came to.
func TestTheRowOfADrainedStopSaysWhatItCameTo(t *testing.T) {
	for name, row := range map[string]struct {
		answer capability.ResumeAnswer
		ended  string
	}{
		"refused": {capability.ResumeAnswer{Status: capability.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"},
			`connection.stop "AUTHORITY_CHANGE_IN_PROGRESS" false`},
		"unknown": {capability.ResumeAnswer{Status: capability.RecordUnknown, Code: "CONNECTOR_STOP_UNCONFIRMED"},
			`connection.stop "CONNECTOR_STOP_UNCONFIRMED" true`},
		"no code": {capability.ResumeAnswer{}, `connection.stop "CONNECTOR_STOP_UNCONFIRMED" true`},
		"done with a code": {capability.ResumeAnswer{Status: capability.RecordDone, Code: "SETTINGS_WRITE_FAILED"},
			`connection.stop "SETTINGS_WRITE_FAILED" true`},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.state.Running = true
			w.stop = func() capability.ResumeAnswer { return row.answer }
			w.launch()
			w.wrote("You connection.stop pending", row.ended)
		})
	}
}

// A connector that is not running but left an effect open was never confirmed
// stopped, so nothing says that it was drained.
func TestAGoneConnectorWithAnOpenEffectIsNotRecordedDrained(t *testing.T) {
	w := compose(t, marked(ready()))
	w.inode = "99"
	// The effect turns out open only once the run holds the slot.
	w.taking = func(name string) {
		if name == "slot" {
			w.set(func() { w.state.Unresolved = true })
		}
	}
	if got := w.launch(); got != CheckFailed || w.view() != connector.StopUnconfirmed {
		t.Fatal(got, w.view())
	}
	if events := w.events(); strings.Contains(events, "record") || strings.Contains(events, "withdraw") {
		t.Fatal(events)
	}
}

// Whatever came between the look and a hold is decided under the holds, both
// before the check of a folder and before its checks are withdrawn.
func TestWhatBeganWhileTheHoldsWereTakenIsNotStoppedUnder(t *testing.T) {
	for name, row := range map[string]struct {
		stopped bool
		begins  func(*world)
	}{
		"a start that finished": {true, func(w *world) {
			w.write(revised)
			w.set(func() { w.state.Running = true })
		}},
		"a start under way": {true, func(w *world) { w.set(func() { w.state.Starting = true }) }},
		"a task":            {false, func(w *world) { w.set(func() { w.facts.Task = true }) }},
		"an Agent":          {false, func(w *world) { w.set(func() { w.facts.Agent = true }) }},
		"a folder edit":     {false, func(w *world) { w.set(func() { w.facts.Editing = true }) }},
		"a pending edit": {false, func(w *world) {
			w.write(func(d *document.Object) *document.Object {
				return revised(d).With("computer.pendingEdit", document.New(document.Pair{Key: "workspaceId", Value: "written"}))
			})
		}},
		"a write of the settings": {false, func(w *world) { w.write(revised) }},
		"Quit":                    {false, func(w *world) { w.set(func() { w.facts.Closed = true }) }},
		"an owner's Stop": {false, func(w *world) {
			gone, cancel := context.WithCancel(context.Background())
			cancel()
			_, _ = w.service.Stop(gone, StopCommand{})
		}},
	} {
		for _, at := range []string{"authority", "slot"} {
			for before, inode := range map[string]string{"the check": "98", "the withdrawal": "99"} {
				t.Run(name+" at the "+at+" before "+before, func(t *testing.T) {
					w := compose(t, marked(ready()))
					// A start is told on a connector that was not running.
					w.state.Running, w.inode = !row.stopped, inode
					w.taking = func(taken string) {
						if taken == at {
							w.taking = nil
							row.begins(w)
						}
					}
					if got := w.launch(); got != Waiting {
						t.Fatal(got)
					}
					events := w.events()
					for _, never := range []string{"stop", "record", "verify", "withdraw"} {
						if strings.Contains(events, never) {
							t.Fatal(events)
						}
					}
				})
			}
		}
	}
}

// A connector that came up while the holds were taken runs, whatever was seen
// before: it is stopped, and only then recorded as drained.
func TestAConnectorThatCameUpIsStoppedBeforeItIsRecorded(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taking = func(name string) {
		if name == "slot" {
			w.set(func() { w.state.Running = true })
		}
	}
	if got := w.launch(); got != Started {
		t.Fatal(got)
	}
	w.expect("measure hold:authority hold:slot stop record release:slot release:authority verify:other/own changed start")
	w.wrote("You connection.stop pending", `connection.stop "" false`)
}

// The resume that could not give it back leaves a connector that came up alone.
func TestAConnectorThatCameUpAndCouldNotComeBackIsLeftRunning(t *testing.T) {
	w := compose(t, marked(ready()).With("connectors.secureMcp.tunnelId", nil))
	w.taking = func(name string) {
		if name == "slot" {
			w.set(func() { w.state.Running = true })
		}
	}
	if got := w.launch(); got != Waiting {
		t.Fatal(got)
	}
	if events := w.events(); strings.Contains(events, "stop") || strings.Contains(events, "record") {
		t.Fatal(events)
	}
}

// The folder was chosen and measured over one document: a write since then is
// not stopped for.
func TestAWriteBehindTheChoiceOfTheFolderStopsNothing(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running = true
	reads := 0
	// The second read is the first one after the folder was chosen.
	w.reading = func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if reads++; reads == 2 {
			w.held = revised(w.held)
		}
	}
	if got := w.launch(); got != Waiting {
		t.Fatalf("%s after %d reads", got, reads)
	}
	if events := w.events(); strings.Contains(events, "stop") || strings.Contains(events, "record") {
		t.Fatal(events)
	}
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
			w.stop = func() capability.ResumeAnswer {
				if name == "Quit" {
					w.set(func() { w.facts.Closed = true })
					close(closed)
					return stopped
				}
				go func() {
					defer close(closed)
					w.close()
				}()
				<-w.service.ctx.Done()
				return stopped
			}
			if got := w.launch(); got != Skipped {
				t.Fatal(got)
			}
			<-closed
			w.expect("measure hold:authority hold:slot stop record release:slot release:authority")
		})
	}
}

// wrote compares the rows written since the last call.
func (w *world) wrote(rows ...string) {
	w.t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Equal(w.rows, rows) {
		w.t.Fatalf("rows\n got %q\nwant %q", w.rows, rows)
	}
	w.rows = nil
}
