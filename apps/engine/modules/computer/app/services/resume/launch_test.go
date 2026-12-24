package resume

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestTheLaunchChecksTheOlderFoldersAndStartsOnce(t *testing.T) {
	w := compose(t, older(ready()))
	if got := w.launch(); got != Started {
		t.Fatal(got)
	}
	w.expect("verify:other verify:written start")
	if got := w.launch(); got != Skipped {
		t.Fatalf("a second launch: %s", got)
	}
	w.expect("")
}

func TestTheLaunchStartsNothingWhereItMayNot(t *testing.T) {
	for name, row := range map[string]func(*world, *LaunchCommand){
		"unsettled folders": func(_ *world, c *LaunchCommand) { c.Settled = false },
		"an unclean end":    func(_ *world, c *LaunchCommand) { c.PreviousRunClean = false },
		"another build":     func(_ *world, c *LaunchCommand) { c.Environment = "dev" },
		"Quit":              func(w *world, _ *LaunchCommand) { w.facts.Closed = true },
		"the owner's start": func(w *world, _ *LaunchCommand) {
			if _, err := w.service.Supersede(context.Background(), SupersedeCommand{}); err != nil {
				w.t.Fatal(err)
			}
		},
		"no settings":         func(w *world, _ *LaunchCommand) { w.held = nil },
		"unreadable settings": func(w *world, _ *LaunchCommand) { w.held = w.held.With("revision", "one") },
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, older(ready()))
			if got := w.launch(func(c *LaunchCommand) { row(w, c) }); got != Skipped {
				t.Fatal(got)
			}
			w.expect("")
		})
	}
}

// The core that takes the place of a lost one resumes, although that run did
// not end cleanly.
func TestTheSuccessorOfALostCoreResumes(t *testing.T) {
	w := compose(t, ready())
	if got := w.launch(func(c *LaunchCommand) { c.PreviousRunClean, c.Successor = false, true }); got != Started {
		t.Fatal(got)
	}
	w.expect("start")
}

func TestAWriteBesideTheCheckWinsOverTheResume(t *testing.T) {
	for name, write := range map[string]func(*document.Object) *document.Object{
		"a second write": revised,
		"a grant":        func(d *document.Object) *document.Object { return d.With("computer.name", "other") },
		"a stop": func(d *document.Object) *document.Object {
			return revised(d).With("connectors.secureMcp.runtime", nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, older(ready()))
			w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
				answer := w.passes(check)
				w.write(write)
				return answer
			}
			if got := w.launch(); got != VerificationRefused {
				t.Fatal(got)
			}
			w.expect("verify:other")
		})
	}
}

func TestAWriteBetweenThePlanAndTheFirstCheckEndsTheResume(t *testing.T) {
	w := compose(t, older(ready()))
	reads := 0
	// The third read is the one after the plan.
	w.reading = func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if reads++; reads == 3 {
			w.held = revised(w.held)
		}
	}
	if got := w.launch(); got != Skipped {
		t.Fatalf("%s after %d reads", got, reads)
	}
	w.expect("")
}

// A start refused for the number made lately sent nothing: it is owed, and goes
// on once the window has moved.
func TestAStartBeyondTheLimitIsOwed(t *testing.T) {
	w := compose(t, older(ready()))
	limited := true
	w.start = func(context.Context) capability.ResumeAnswer {
		if limited {
			return capability.ResumeAnswer{Status: capability.RecordRefused, Code: capability.CodeStartLimit}
		}
		return stopped
	}
	if got := w.launch(); got != Waiting || !w.restoring() {
		t.Fatal(got, w.restoring())
	}
	until(t, func() bool { return w.pending() == 1 })
	w.events()
	w.set(func() { limited = false })
	w.fire()
	if events := w.events(); !strings.HasSuffix(events, "start") {
		t.Fatal(events)
	}
	// Given back: nothing is left to restore.
	if w.restoring() {
		t.Fatal("a connection that came back is still restored")
	}
}

// Farol says that it is restoring from the run that starts until the connection
// is back or it will not try by itself.
func TestOnlyAStartFarolStillMeansToMakeIsRestoring(t *testing.T) {
	refused := func(code string) capability.ResumeAnswer {
		return capability.ResumeAnswer{Status: capability.RecordRefused, Code: code}
	}
	t.Run("while the start is under way", func(t *testing.T) {
		w := compose(t, ready())
		under := false
		w.start = func(context.Context) capability.ResumeAnswer {
			under = w.restoring()
			return refused(string(connector.RefusedStart))
		}
		if w.restoring() {
			t.Fatal("restoring before the launch")
		}
		if got := w.launch(); got != StartRefused || !under || w.restoring() {
			t.Fatal(got, under, w.restoring())
		}
	})
	t.Run("not where nothing may resume", func(t *testing.T) {
		w := compose(t, ready())
		crashed := func(command *LaunchCommand) { command.PreviousRunClean = false }
		if got := w.launch(crashed); got != Skipped || w.restoring() {
			t.Fatal(got, w.restoring())
		}
	})
	t.Run("not after the owner's Stop", func(t *testing.T) {
		w := compose(t, ready())
		w.start = func(context.Context) capability.ResumeAnswer {
			return refused(string(connector.RefusedRunning))
		}
		if got := w.launch(); got != Waiting || !w.restoring() {
			t.Fatal(got, w.restoring())
		}
		w.stopTaken()
		if w.restoring() {
			t.Fatal("restoring under the owner's Stop")
		}
		w.stopAnswered()
		w.idle()
		if w.restoring() {
			t.Fatal("restoring after the owner's Stop")
		}
	})
	t.Run("while the folder of a mark is waited for", func(t *testing.T) {
		w := compose(t, marked(ready()))
		w.taken["slot"] = true
		if got := w.launch(); got != Waiting || !w.restoring() {
			t.Fatal(got, w.restoring())
		}
	})
	t.Run("not for a mark over a run that did not end cleanly", func(t *testing.T) {
		w := compose(t, marked(ready()))
		w.taken["slot"] = true
		crashed := func(command *LaunchCommand) { command.PreviousRunClean = false }
		if got := w.launch(crashed); got != Waiting || w.restoring() {
			t.Fatal(got, w.restoring())
		}
	})
}

func TestAnUnknownAnswerIsNeverARefusalAndNothingRepeatsIt(t *testing.T) {
	answer := func(status capability.RecordStatus, code string) capability.ResumeAnswer {
		return capability.ResumeAnswer{Status: status, Code: code}
	}
	checks := func(status capability.RecordStatus, code string) func(*world) {
		return func(w *world) {
			w.verify = func(context.Context, capability.ResumeVerification) capability.ResumeAnswer {
				return answer(status, code)
			}
		}
	}
	starts := func(status capability.RecordStatus) func(*world) {
		return func(w *world) {
			w.start = func(context.Context) capability.ResumeAnswer { return answer(status, "") }
		}
	}
	for name, row := range map[string]struct {
		change func(*world)
		want   Outcome
		events string
	}{
		"an unknown check":   {checks(capability.RecordUnknown, ""), Unknown, "verify:other reread"},
		"an unknown start":   {starts(capability.RecordUnknown), Unknown, "verify:other verify:written start"},
		"a refused start":    {starts(capability.RecordRefused), StartRefused, "verify:other verify:written start"},
		"a recorded refusal": {checks(capability.RecordDone, "WORKSPACE_DENIED"), VerificationRefused, "verify:other"},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, older(ready()))
			row.change(w)
			if got := w.launch(); got != row.want {
				t.Fatal(got)
			}
			w.answered()
			w.expect(row.events)
			if w.pending() != 0 {
				t.Fatal("a wait repeats it")
			}
		})
	}
}

func TestBeforeTheLaunchACommandLeavesNothing(t *testing.T) {
	w := compose(t, marked(ready()))
	w.answered()
	w.expect("")
}
