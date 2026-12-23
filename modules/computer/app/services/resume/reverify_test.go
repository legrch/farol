package resume

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
)

func denies(context.Context, capability.ResumeVerification) capability.ResumeAnswer {
	return capability.ResumeAnswer{Status: capability.RecordRefused, Code: "WORKSPACE_DENIED"}
}

func TestAMarkIsSettledAtLaunchAndTheConnectionComesBack(t *testing.T) {
	w := compose(t, marked(ready()))
	if got := w.launch(); got != Started {
		t.Fatal(got)
	}
	// With no record of the write left, the first folder is the marked one.
	w.expect("measure hold:authority hold:slot record release:slot release:authority verify:other/own changed start")
	if w.view() != "" {
		t.Fatal(w.view())
	}
}

func TestAMarkIsSettledThoughTheLaunchMayNotResume(t *testing.T) {
	w := compose(t, marked(ready()))
	if got := w.launch(unsettled); got != Passed {
		t.Fatal(got)
	}
	if events := w.events(); w.document().Flag("setup.computer.outcomeUnknown") || strings.Contains(events, "start") {
		t.Fatal(events)
	}
}

func TestTheStepWaitsWhileAnythingIsBusy(t *testing.T) {
	for name, row := range map[string]struct{ busy, free func(*world) }{
		"an edit":      {func(w *world) { w.facts.Editing = true }, func(w *world) { w.facts.Editing = false }},
		"an Agent":     {func(w *world) { w.facts.Agent = true }, func(w *world) { w.facts.Agent = false }},
		"a start":      {func(w *world) { w.state.Starting = true }, func(w *world) { w.state.Starting = false }},
		"the slot":     {func(w *world) { w.taken["slot"] = true }, func(w *world) { w.taken["slot"] = false }},
		"a change":     {func(w *world) { w.taken["authority"] = true }, func(w *world) { w.taken["authority"] = false }},
		"a task in it": {func(w *world) { w.facts.Task, w.state.Running = true, true }, func(w *world) { w.facts.Task = false }},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			row.busy(w)
			if got := w.launch(); got != Waiting || w.view() != connector.WaitingFolder {
				t.Fatal(got, w.view())
			}
			for range 3 {
				w.fire()
			}
			if events := w.events(); strings.Contains(events, "verify") || strings.Contains(events, "stop") {
				t.Fatal(events)
			}
			w.set(func() { row.free(w) })
			w.fire()
			if w.view() != "" {
				t.Fatal(w.view())
			}
		})
	}
}

func TestTwoFailedChecksWithdrawEveryCheckAndKeepTheDebt(t *testing.T) {
	w := compose(t, marked(ready()))
	w.verify = denies
	if got := w.launch(); got != CheckFailed || w.pending() != 1 {
		t.Fatal(got)
	}
	w.events()
	// No command cuts the delay short.
	w.answered()
	w.expect("")
	w.fire()
	w.expect("measure verify:other/own withdraw:other withdraw:written changed")
	w.answered()
	w.expect("")
	if w.view() != connector.FailedFolder || w.pending() != 0 ||
		w.document().Text("setup.connect.unavailable") != "CONNECTOR_UPDATE_DRAINED" {
		t.Fatal(w.view())
	}
}

func TestAMarkTheOwnerEndedGivesBackAStoppedConnector(t *testing.T) {
	w := compose(t, ready())
	w.launch(unsettled, func(c *LaunchCommand) { c.PreviousRunClean = false })
	w.state.Running = true
	w.verify = denies
	w.write(marked)
	w.answered()
	w.events()
	w.write(func(d *document.Object) *document.Object { return checked(d, "written") })
	w.answered()
	w.expect("cancel-wait start")
}

func TestAnotherDirectoryAtThePathIsNotChecked(t *testing.T) {
	for name, change := range map[string]func(*world){
		"another inode": func(w *world) { w.inode = "99" },
		"nothing":       func(w *world) { w.missing = true },
		"no folder":     func(w *world) { w.held = w.held.With("computer.workspaces", []any{}) },
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			change(w)
			if got := w.launch(); got != CheckFailed || w.view() != connector.FailedFolder {
				t.Fatal(got, w.view())
			}
			if events := w.events(); strings.Contains(events, "verify") {
				t.Fatal(events)
			}
		})
	}
}

// The check runs over the document the drain published: a write since then
// costs no attempt, three times.
func TestAnotherWriteBeatsTheCheckThreeTimesForFree(t *testing.T) {
	w := compose(t, marked(ready()))
	checks := 0
	w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
		checks++
		w.write(revised)
		return w.passes(check)
	}
	w.launch()
	for w.pending() > 0 && checks < 10 {
		w.fire()
	}
	if checks != 5 || w.view() != connector.FailedFolder {
		t.Fatal(checks, w.view())
	}
}

func TestAWithdrawalThatWasNotSavedIsOwed(t *testing.T) {
	w := compose(t, marked(ready()))
	w.inode, w.withdraw = "99", capability.RecordRefused
	if got := w.launch(); got != Waiting || w.view() != connector.WaitingFolder {
		t.Fatal(got, w.view())
	}
	w.set(func() { w.withdraw = capability.RecordDone })
	w.fire()
	if w.view() != connector.FailedFolder {
		t.Fatal(w.view())
	}
}

// What may have happened is not sent again: no wait is armed, no command
// repeats it, and the window offers the ordinary check of the folder.
func TestAnUnknownOutcomeIsNotSentAgainWhileTheMarkStands(t *testing.T) {
	for name, row := range map[string]struct {
		change func(*world)
		events string
	}{
		"of the check": {func(w *world) {
			w.verify = func(context.Context, capability.ResumeVerification) capability.ResumeAnswer {
				return capability.ResumeAnswer{Status: capability.RecordUnknown}
			}
		}, "measure hold:authority hold:slot stop record release:slot release:authority verify:other/own changed"},
		"of the drained record": {func(w *world) { w.recorded = capability.RecordUnknown },
			"measure hold:authority hold:slot stop record release:slot release:authority changed"},
		"of the record before a withdrawal": {func(w *world) { w.inode, w.recorded = "99", capability.RecordUnknown },
			"measure hold:authority hold:slot stop record release:slot release:authority changed"},
		"of a withdrawal": {func(w *world) { w.inode, w.withdraw = "99", capability.RecordUnknown },
			"measure hold:authority hold:slot stop record release:slot release:authority withdraw:other changed"},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.state.Running = true
			row.change(w)
			if got := w.launch(); got != Unknown || w.view() != connector.FailedFolder || w.pending() != 0 {
				t.Fatal(got, w.view(), w.pending())
			}
			w.expect(row.events)
			w.answered()
			w.expect("")
			// The owner's own check ends the mark, and the connector Farol
			// stopped comes back.
			w.set(func() { w.recorded = capability.RecordDone })
			w.write(func(d *document.Object) *document.Object { return checked(d, "written") })
			w.answered()
			if events := w.events(); !strings.HasSuffix(events, "start") {
				t.Fatal(events)
			}
		})
	}
}

// A check whose answer was lost had been written: the next look only reads the
// document, finds the mark gone and gives the connection back.
func TestALostReplyOfAWrittenCheckIsFoundInTheDocument(t *testing.T) {
	w := compose(t, marked(ready()))
	w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
		w.passes(check)
		return capability.ResumeAnswer{Status: capability.RecordUnknown}
	}
	if got := w.launch(); got != Unknown {
		t.Fatal(got)
	}
	w.events()
	w.answered()
	w.expect("start")
}

func TestNoStopBehindAConnectionThatCouldNotComeBack(t *testing.T) {
	w := compose(t, marked(ready()).With("connectors.secureMcp.runtime", nil))
	w.state.Running = true
	if got := w.launch(); got != Waiting {
		t.Fatal(got)
	}
	if events := w.events(); strings.Contains(events, "stop") {
		t.Fatal(events)
	}
}
