package resume

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/domain/document"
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
	if got := w.launch(); got != Waiting {
		t.Fatal(got)
	}
	until(t, func() bool { return w.pending() == 1 })
	w.events()
	w.set(func() { limited = false })
	w.fire()
	if events := w.events(); !strings.HasSuffix(events, "start") {
		t.Fatal(events)
	}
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
