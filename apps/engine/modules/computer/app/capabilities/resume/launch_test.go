package resume

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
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
	for name, row := range map[string]func(*world, *capabilityport.ConnectionLaunch){
		"unsettled folders": func(_ *world, c *capabilityport.ConnectionLaunch) { c.Settled = false },
		"an unclean end":    func(_ *world, c *capabilityport.ConnectionLaunch) { c.PreviousRunClean = false },
		"another build":     func(_ *world, c *capabilityport.ConnectionLaunch) { c.Environment = "dev" },
		"Quit":              func(w *world, _ *capabilityport.ConnectionLaunch) { w.facts.Closed = true },
		"the owner's start": func(w *world, _ *capabilityport.ConnectionLaunch) {
			w.service.Supersede()
		},
		"no settings":         func(w *world, _ *capabilityport.ConnectionLaunch) { w.held = nil },
		"unreadable settings": func(w *world, _ *capabilityport.ConnectionLaunch) { w.held = w.held.With("revision", "one") },
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, older(ready()))
			if got := w.launch(func(c *capabilityport.ConnectionLaunch) { row(w, c) }); got != skipped {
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
	if got := w.launch(func(c *capabilityport.ConnectionLaunch) { c.PreviousRunClean, c.Successor = false, true }); got != started {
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
			w.verify = func(_ context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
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

func TestAnUnknownAnswerIsNeverARefusalAndNothingRepeatsIt(t *testing.T) {
	answer := func(status connector.RecordStatus, code string) capabilityport.ResumeAnswer {
		return capabilityport.ResumeAnswer{
			Status: status,
			Code:   code,
		}
	}
	checks := func(status connector.RecordStatus, code string) func(*world) {
		return func(w *world) {
			w.verify = func(context.Context, capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
				return answer(status, code)
			}
		}
	}
	starts := func(status connector.RecordStatus) func(*world) {
		return func(w *world) {
			w.start = func(context.Context) capabilityport.ConnectionAnswer {
				return capabilityport.ConnectionAnswer{Status: status}
			}
		}
	}
	for name, row := range map[string]struct {
		change func(*world)
		want   outcome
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

func TestTheConnectionIsAnsweredByTheResumeOwner(t *testing.T) {
	ctx := context.Background()
	w := compose(t, ready())
	connection := w.service
	outcome, err := connection.Launch(ctx, launching())
	if err != nil || outcome == "" {
		t.Fatal(outcome, err)
	}
	w.idle()
	// Nothing was ended for a change, so nothing is given back.
	if refusal := connection.GivesBack(); refusal != domain.ErrConnectorStart {
		t.Fatal(refusal)
	}
	if view := connection.View(ctx); view.Check == connector.FailedFolder || view.Restoring {
		t.Fatal(view.Check, view.Restoring)
	}
	if err := connection.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	connection.Stopped(connector.StopRecord(0))
	if err := connection.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
