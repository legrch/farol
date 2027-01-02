package resume

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// A start refused for the number made lately sent nothing: it is owed, and goes
// on once the window has moved.
func TestAStartBeyondTheLimitIsOwed(t *testing.T) {
	w := compose(t, older(ready()))
	limited := true
	w.start = func(context.Context) capabilityport.ConnectionAnswer {
		if limited {
			return capabilityport.ConnectionAnswer{
				Status: connector.RecordRefused,
				Code:   capabilityport.CodeStartLimit,
			}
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

func TestALaunchRefusedForWhatHoldsNowIsAskedAgain(t *testing.T) {
	for _, code := range []domain.ConnectorRefusal{domain.ErrConnectorRunning, domain.ErrConnectorAuthority} {
		t.Run(string(code), func(t *testing.T) {
			busy := func(context.Context) capabilityport.ConnectionAnswer {
				return capabilityport.ConnectionAnswer{
					Status: connector.RecordRefused,
					Code:   string(code),
				}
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

func TestStopWaitsForNothingElse(t *testing.T) {
	w := compose(t, older(ready()))
	w.verify = func(_ context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
		w.stopTaken()
		w.stopAnswered()
		return w.passes(check)
	}
	if got := w.launch(); got != verificationRefused {
		t.Fatal(got)
	}
	w.expect("verify:other")
}
