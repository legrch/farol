package resume

import (
	"context"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func denies(context.Context, capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
	return capabilityport.ResumeAnswer{
		Status: connector.RecordRefused,
		Code:   "WORKSPACE_DENIED",
	}
}

func TestAMarkIsSettledAtLaunchAndTheConnectionComesBack(t *testing.T) {
	w := compose(t, marked(ready()))
	if got := w.launch(); got != started {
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
	if got := w.launch(unsettled); got != passed {
		t.Fatal(got)
	}
	if events := w.events(); w.document().Flag("setup.computer.outcomeUnknown") || strings.Contains(events, "start") {
		t.Fatal(events)
	}
}

// What the launch may not give back, no later look at the mark gives back either:
// the withdrawal of the folders that are gone may have been refused over the very
// hold that the mark waits for.
func TestAMarkThatWaitedGivesNothingBackOverUnsettledFolders(t *testing.T) {
	for name, row := range map[string]struct {
		look func(*world)
		told func(*capabilityport.ConnectionLaunch)
	}{
		"after the wait":                 {(*world).fire, func(*capabilityport.ConnectionLaunch) {}},
		"after a command":                {(*world).answered, func(*capabilityport.ConnectionLaunch) {}},
		"for the successor of an engine": {(*world).fire, func(c *capabilityport.ConnectionLaunch) { c.Successor = true }},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.taken["authority"] = true
			if got := w.launch(unsettled, row.told); got != waiting || w.restoring() {
				t.Fatal(got, w.restoring())
			}
			w.set(func() { w.taken["authority"] = false })
			row.look(w)
			w.answered()
			if events := w.events(); w.document().Flag("setup.computer.outcomeUnknown") || !strings.Contains(events, "verify:other") || strings.Contains(events, "start") {
				t.Fatal(events)
			}
		})
	}
}

// The owner's Stop of a connector that nothing runs any more is recorded over a
// mark too, so that no look after the mark has anything to give back.
func TestAMarkOverAStoppedConnectionStartsNothing(t *testing.T) {
	held, err := settings.Recorded(func(s connector.Settings) (connector.Delta, error) {
		return connector.PublishStop(s, connector.Stop{Purpose: connector.StopRequested}, "2026-10-01T01:00:00.000Z")
	})(marked(ready()))
	if err != nil {
		t.Fatal(err)
	}
	w := compose(t, held)
	if got := w.launch(func(c *capabilityport.ConnectionLaunch) { c.Successor = true }); got != passed {
		t.Fatal(got)
	}
	w.answered()
	if events := w.events(); w.document().Flag("setup.computer.outcomeUnknown") || strings.Contains(events, "start") {
		t.Fatal(events)
	}
}

func TestTheStepWaitsWhileAnythingIsBusy(t *testing.T) {
	for name, row := range map[string]struct {
		busy func(*world)
		free func(*world)
	}{
		"a start":      {func(w *world) { w.state.Starting = true }, func(w *world) { w.state.Starting = false }},
		"the slot":     {func(w *world) { w.taken["slot"] = true }, func(w *world) { w.taken["slot"] = false }},
		"a change":     {func(w *world) { w.taken["authority"] = true }, func(w *world) { w.taken["authority"] = false }},
		"a task in it": {func(w *world) { w.facts.Task, w.state.Running = true, true }, func(w *world) { w.facts.Task = false }},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			row.busy(w)
			if got := w.launch(); got != waiting || w.view() != connector.WaitingFolder {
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
	if got := w.launch(); got != checkFailed || w.pending() != 1 {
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
	w.launch(unsettled, func(c *capabilityport.ConnectionLaunch) { c.PreviousRunClean = false })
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
			if got := w.launch(); got != checkFailed || w.view() != connector.FailedFolder {
				t.Fatal(got, w.view())
			}
			if events := w.events(); strings.Contains(events, "verify") {
				t.Fatal(events)
			}
		})
	}
}

// A folder that did not answer in time is not a failed check: however often it
// happens, no attempt is spent and no folder loses its check.
func TestAFolderThatWasNotReadInTimeIsWaitedFor(t *testing.T) {
	w := compose(t, marked(ready()))
	w.verify = func(context.Context, capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
		return capabilityport.ResumeAnswer{
			Status: connector.RecordRefused,
			Code:   "WORKSPACE_VERIFICATION_FAILED",
			Unread: true,
		}
	}
	if got := w.launch(); got != waiting {
		t.Fatal(got)
	}
	for range 3 {
		w.fire()
	}
	if events := w.events(); w.view() != connector.WaitingFolder || strings.Contains(events, "withdraw") {
		t.Fatal(w.view(), events)
	}
	w.set(func() { w.verify = nil })
	w.fire()
	if w.view() != "" || w.document().Flag("setup.computer.outcomeUnknown") {
		t.Fatal(w.view())
	}
}

// A folder that cannot be measured in time is neither gone nor another one:
// nothing is checked, stopped or withdrawn, however often it happens.
func TestAFolderThatIsNotMeasuredInTimeIsWaitedFor(t *testing.T) {
	w := compose(t, marked(ready()))
	w.unmeasured, w.state.Running = true, true
	if got := w.launch(); got != waiting {
		t.Fatal(got)
	}
	for range 3 {
		w.fire()
	}
	events := w.events()
	if w.view() != connector.WaitingFolder || strings.Contains(events, "verify") || strings.Contains(events, "stop") ||
		strings.Contains(events, "withdraw") {
		t.Fatal(w.view(), events)
	}
	w.set(func() { w.unmeasured = false })
	w.fire()
	if w.view() != "" {
		t.Fatal(w.view())
	}
}

// The check runs over the document the drain published: a write since then
// costs no attempt, three times.
func TestAnotherWriteBeatsTheCheckThreeTimesForFree(t *testing.T) {
	w := compose(t, marked(ready()))
	checks := 0
	w.verify = func(_ context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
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
	w.inode, w.withdraw = "99", connector.RecordRefused
	if got := w.launch(); got != waiting || w.view() != connector.WaitingFolder {
		t.Fatal(got, w.view())
	}
	w.set(func() { w.withdraw = connector.RecordDone })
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
		"of a check the file does not settle": {func(w *world) {
			w.unreadable = true
			w.verify = func(context.Context, capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
				return capabilityport.ResumeAnswer{Status: connector.RecordUnknown}
			}
		}, "measure hold:authority hold:slot stop record release:slot release:authority verify:other/own reread changed"},
		"of the drained record": {func(w *world) { w.recorded = connector.RecordUnknown },
			"measure hold:authority hold:slot stop record release:slot release:authority changed"},
		"of the record before a withdrawal": {func(w *world) { w.inode, w.recorded = "99", connector.RecordUnknown },
			"measure hold:authority hold:slot stop record release:slot release:authority changed"},
		"of a withdrawal": {func(w *world) { w.inode, w.withdraw = "99", connector.RecordUnknown },
			"measure hold:authority hold:slot stop record release:slot release:authority withdraw:other changed"},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.state.Running = true
			row.change(w)
			if got := w.launch(); got != unknown || w.view() != connector.FailedFolder || w.pending() != 0 {
				t.Fatal(got, w.view(), w.pending())
			}
			w.expect(row.events)
			w.answered()
			w.expect("")
			// The owner's own check ends the mark, and the connector Farol
			// stopped comes back.
			w.set(func() { w.recorded = connector.RecordDone })
			w.write(func(d *document.Object) *document.Object { return checked(d, "written") })
			w.answered()
			if events := w.events(); !strings.HasSuffix(events, "start") {
				t.Fatal(events)
			}
		})
	}
}

// unanswered is a check whose answer did not come: nothing says what became of it.
func unanswered(context.Context, capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
	return capabilityport.ResumeAnswer{
		Status: connector.RecordUnknown,
		Code:   "WORKSPACE_READ_FAILED",
	}
}

// A check whose answer was lost had been written: reading the file again shows
// it, the check is done and the connection comes back.
func TestALostReplyOfAWrittenCheckIsFoundInTheDocument(t *testing.T) {
	w := compose(t, marked(ready()))
	w.verify = func(ctx context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
		w.passes(check)
		return unanswered(ctx, check)
	}
	if got := w.launch(); got != started {
		t.Fatal(got)
	}
	w.expect("measure hold:authority hold:slot record release:slot release:authority verify:other/own reread changed start")
	if w.view() != "" {
		t.Fatal(w.view())
	}
}

// Where the file cannot be read, a written check is found by the next look,
// which only reads the document.
func TestAWrittenCheckThatCannotBeReadAgainIsFoundByTheNextLook(t *testing.T) {
	w := compose(t, marked(ready()))
	w.unreadable = true
	w.verify = func(ctx context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
		w.passes(check)
		return unanswered(ctx, check)
	}
	if got := w.launch(); got != unknown {
		t.Fatal(got)
	}
	w.events()
	w.answered()
	w.expect("start")
}

// The file is as it was before the check: nothing was recorded. That was one
// attempt, and Farol looks again after the delay.
func TestAnUnknownCheckThatRecordedNothingIsMadeAgain(t *testing.T) {
	w := compose(t, marked(ready()))
	w.state.Running, w.verify = true, unanswered
	if got := w.launch(); got != checkFailed || w.pending() != 1 || w.view() != connector.CheckingFolder {
		t.Fatal(got, w.pending(), w.view())
	}
	w.expect("measure hold:authority hold:slot stop record release:slot release:authority verify:other/own reread wait")
	// No command cuts the delay short.
	w.answered()
	w.expect("")
	w.set(func() { w.verify = nil })
	w.fire()
	w.expect("measure verify:other/own changed start")
	if w.view() != "" || w.document().Flag("setup.computer.outcomeUnknown") {
		t.Fatal(w.view())
	}
}

// failed is a check that reached its end and did not pass.
func failed(context.Context, capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
	return capabilityport.ResumeAnswer{
		Status: connector.RecordDone,
		Code:   "WORKSPACE_VERIFICATION_FAILED",
	}
}

// A check that did not end judged nothing. Farol makes it a second time by
// itself; where that one does not end either, nothing is withdrawn and no third
// is sent, whatever happens later.
func TestTwoUnknownChecksWithdrawNothing(t *testing.T) {
	for name, first := range map[string]func(context.Context, capabilityport.ResumeVerification) capabilityport.ResumeAnswer{
		"both unknown":            unanswered,
		"failed and then unknown": failed,
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.verify = first
			if got := w.launch(); got != checkFailed || w.pending() != 1 {
				t.Fatal(got, w.pending())
			}
			w.events()
			w.set(func() { w.verify = unanswered })
			w.fire()
			w.expect("measure verify:other/own reread changed")
			if w.view() != connector.FailedFolder || w.pending() != 0 {
				t.Fatal(w.view(), w.pending())
			}
			w.answered()
			w.write(revised)
			w.answered()
			w.expect("")
		})
	}
}

// A check that reached its end and failed is a judgement of the folder, and the
// newest one: as the second attempt it takes the checks away.
func TestAFailedCheckAfterAnUnknownOneKeepsTheOrdinaryRule(t *testing.T) {
	w := compose(t, marked(ready()))
	w.verify = unanswered
	if got := w.launch(); got != checkFailed {
		t.Fatal(got)
	}
	w.events()
	w.set(func() { w.verify = failed })
	w.fire()
	w.expect("measure verify:other/own withdraw:other withdraw:written changed")
	if w.view() != connector.FailedFolder || w.pending() != 0 {
		t.Fatal(w.view(), w.pending())
	}
}

// Another document than the one checked, the mark still standing, says nothing
// about this check: it is not sent again.
func TestAnUnknownCheckOverAMovedDocumentIsNotSentAgain(t *testing.T) {
	w := compose(t, marked(ready()))
	w.verify = func(ctx context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
		w.write(revised)
		return unanswered(ctx, check)
	}
	if got := w.launch(); got != unknown || w.view() != connector.FailedFolder || w.pending() != 0 {
		t.Fatal(got, w.view(), w.pending())
	}
	w.events()
	w.answered()
	w.expect("")
}

// replaced is the document with another directory bound for the marked folder.
func replaced(d *document.Object) *document.Object {
	workspaces := []any{}
	for _, member := range d.List("computer.workspaces") {
		folder := member.(*document.Object)
		if folder.Text("workspaceId") == "written" {
			folder = folder.With("root", "/elsewhere").With("rootIdentity",
				document.New(document.Pair{
					Key:   "device",
					Value: "5",
				}, document.Pair{
					Key:   "inode",
					Value: "99",
				}))
		}
		workspaces = append(workspaces, folder)
	}
	return revised(d).With("computer.workspaces", workspaces)
}

// A measurement of a folder that the settings have left since says nothing about
// the present ones: nothing is spent, stopped or withdrawn.
func TestAMeasurementOfAMovedDocumentDecidesNothing(t *testing.T) {
	for name, write := range map[string]func(*document.Object) *document.Object{
		"the settings": revised,
		"the folder":   replaced,
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.state.Running, w.inode = true, "99"
			w.measuring = func() {
				w.measuring = nil
				w.write(write)
			}
			if got := w.launch(); got != waiting {
				t.Fatal(got)
			}
			w.expect("measure wait changed")
			// The check was not spent: the present folders are measured and checked.
			w.set(func() { w.inode = "98" })
			w.fire()
			if events := w.events(); !strings.Contains(events, "verify:") || strings.Contains(events, "withdraw") {
				t.Fatal(events)
			}
		})
	}
}

// Only the withdrawals' own writes may move the document while they are sent.
func TestAWriteAmongTheWithdrawalsEndsThem(t *testing.T) {
	for name, row := range map[string]struct {
		hook func(*world) *func()
		sent string
	}{
		"behind the drained record": {func(w *world) *func() { return &w.drained }, ""},
		"between two":               {func(w *world) *func() { return &w.withdrawing }, "withdraw:other "},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, marked(ready()))
			w.state.Running, w.inode = true, "99"
			hook := row.hook(w)
			*hook = func() {
				*hook = nil
				w.write(revised)
			}
			if got := w.launch(); got != waiting || w.view() != connector.WaitingFolder {
				t.Fatal(got, w.view())
			}
			w.expect("measure hold:authority hold:slot stop record release:slot release:authority " +
				row.sent + "wait changed")
			w.fire()
			if w.view() != connector.FailedFolder {
				t.Fatal(w.view(), w.events())
			}
		})
	}
}

func TestNoStopBehindAConnectionThatCouldNotComeBack(t *testing.T) {
	w := compose(t, marked(ready()).With("connectors.secureMcp.runtime", nil))
	w.state.Running = true
	if got := w.launch(); got != waiting {
		t.Fatal(got)
	}
	if events := w.events(); strings.Contains(events, "stop") {
		t.Fatal(events)
	}
}

// No connector is started while the approval it serves is owed: the start is
// kept and made once the approval is published.
func TestNoConnectorIsStartedWhileTheApprovalIsOwed(t *testing.T) {
	for name, held := range map[string]*document.Object{
		"the plain resume":  ready(),
		"after a file mark": marked(ready()),
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, held)
			w.unpublished = true
			if got := w.launch(); got != waiting {
				t.Fatal(got)
			}
			w.fire()
			if events := w.events(); strings.Contains(events, "start") || strings.Count(events, "owed") != 2 {
				t.Fatal(events)
			}
			w.set(func() { w.unpublished = false })
			w.fire()
			w.expect("start")
		})
	}
}

// A check of unknown outcome in the plain resume is settled by the file: the
// resume goes on only where it shows exactly this check, and never sends it
// again.
func TestAnUnknownCheckOfThePlainResumeIsSettledByTheFile(t *testing.T) {
	for name, row := range map[string]struct {
		written    bool
		unreadable bool
		want       outcome
	}{
		"written and unanswered": {written: true, want: started},
		"not written":            {want: unknown},
		"unreadable":             {written: true, unreadable: true, want: unknown},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, older(ready()))
			w.unreadable = row.unreadable
			w.verify = func(ctx context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
				if row.written {
					w.passes(check)
				}
				return unanswered(ctx, check)
			}
			got := w.launch()
			events := w.events()
			if got != row.want || strings.Contains(events, "start") != (row.want == started) || !strings.Contains(events, "reread") ||
				strings.Count(events, "verify:other") > 1 || strings.Count(events, "verify:written") > 1 {
				t.Fatal(got, events)
			}
		})
	}
}

func TestAMovedMarkIsToldWhereSomeoneListens(t *testing.T) {
	told := 0
	(&Capability{deps: Deps{Connection: movement(func() { told++ })}}).changed()
	(&Capability{}).changed()
	if told != 1 {
		t.Fatal(told)
	}
}
