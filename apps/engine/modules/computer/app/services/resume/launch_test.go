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
	if got := w.launch(); got != started {
		t.Fatal(got)
	}
	w.expect("verify:other verify:written start")
	if got := w.launch(); got != skipped {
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
			if got := w.launch(func(c *LaunchCommand) { row(w, c) }); got != skipped {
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
	if got := w.launch(func(c *LaunchCommand) { c.PreviousRunClean, c.Successor = false, true }); got != started {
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
			if got := w.launch(); got != verificationRefused {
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
	if got := w.launch(); got != skipped {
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
			return capability.ResumeAnswer{Status: connector.RecordRefused, Code: capability.CodeStartLimit}
		}
		return stopped
	}
	if got := w.launch(); got != waiting || !w.restoring() {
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

func TestAnUnknownAnswerIsNeverARefusalAndNothingRepeatsIt(t *testing.T) {
	answer := func(status connector.RecordStatus, code string) capability.ResumeAnswer {
		return capability.ResumeAnswer{Status: status, Code: code}
	}
	checks := func(status connector.RecordStatus, code string) func(*world) {
		return func(w *world) {
			w.verify = func(context.Context, capability.ResumeVerification) capability.ResumeAnswer {
				return answer(status, code)
			}
		}
	}
	starts := func(status connector.RecordStatus) func(*world) {
		return func(w *world) {
			w.start = func(context.Context) capability.ResumeAnswer { return answer(status, "") }
		}
	}
	for name, row := range map[string]struct {
		change func(*world)
		want   Outcome
		events string
	}{
		"an unknown check":   {checks(connector.RecordUnknown, ""), unknown, "verify:other reread"},
		"an unknown start":   {starts(connector.RecordUnknown), unknown, "verify:other verify:written start"},
		"a refused start":    {starts(connector.RecordRefused), startRefused, "verify:other verify:written start"},
		"a recorded refusal": {checks(connector.RecordDone, "WORKSPACE_DENIED"), verificationRefused, "verify:other"},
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

func TestALaunchRefusedForWhatHoldsNowIsAskedAgain(t *testing.T) {
	for _, code := range []connector.Refusal{connector.RefusedRunning, connector.RefusedAuthority} {
		t.Run(string(code), func(t *testing.T) {
			busy := func(context.Context) capability.ResumeAnswer {
				return capability.ResumeAnswer{Status: connector.RecordRefused, Code: string(code)}
			}
			w := compose(t, ready())
			w.start = busy
			if got := w.launch(); got != waiting {
				t.Fatal(got)
			}
			w.fire()
			w.armed()
			w.set(func() { w.start = nil })
			w.fire()
			w.expect("start wait start wait start")
			if w.pending() != 0 || !w.State().Running {
				t.Fatal("connection not restored exactly once", w.pending())
			}
			for name, end := range map[string]func(*world){
				"Stop":         func(w *world) { w.stopTaken(); w.stopAnswered(); w.idle() },
				"new revision": func(w *world) { w.write(revised); w.fire() },
				"Quit":         func(w *world) { w.set(func() { w.facts.Closed = true }); w.fire() },
			} {
				t.Run(name, func(t *testing.T) {
					w := compose(t, ready())
					w.start = busy
					if got := w.launch(); got != waiting {
						t.Fatal(got)
					}
					w.armed()
					w.expect("start wait")
					w.set(func() { w.start = nil })
					end(w)
					if events := w.events(); w.pending() != 0 || w.State().Running || strings.Contains(events, "start") {
						t.Fatal("launch retried", events, w.pending())
					}
				})
			}
		})
	}
}
