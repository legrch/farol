package start

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// The read of what the client runs may take long: a withdrawal ends it.
func TestAWithdrawalEndsTheReadOfTheResources(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.hooks["resources"] = func() { withdraw(t, w, s) }
	outcome := run(t, s, connector.StartByOwner)
	if !errors.Is(w.resourcesEnded, context.Canceled) || outcome.Status == connector.RecordDone || w.called("configure") {
		t.Fatal(w.resourcesEnded, outcome.Status, w.calls())
	}
}

// The reads of what the client runs and is, and its doctor, may take long: a
// withdrawal ends them. One that failed so found nothing wrong: the start answers
// as any withdrawn one does, never with the step's own refusal, and records
// nothing. Before the open nothing was written, so the answer is refused.
func TestAWithdrawnReadIsToldAsAWithdrawalAndRecordsNothing(t *testing.T) {
	for step, status := range map[string]connector.RecordStatus{
		"probe":     connector.RecordRefused,
		"resources": connector.RecordUnknown,
		"doctor":    connector.RecordUnknown,
	} {
		for _, by := range []string{"cancel", "quit"} {
			w, s := newWorld(t, "stopped")
			if step == "probe" {
				// A shipped client that is not the saved one is probed first.
				s.deps.Shipped = func() *tunnel.Executable {
					return &tunnel.Executable{
						Path:   "/shipped",
						SHA256: build,
					}
				}
			}
			w.hooks[step] = func() {
				// Quit closes the desktop's admission, then stops.
				if by == "quit" {
					w.mu.Lock()
					w.closed = true
					w.mu.Unlock()
				}
				withdraw(t, w, s)
			}
			outcome := run(t, s, connector.StartByOwner)
			ended := map[string]error{
				"probe":     w.probeEnded,
				"resources": w.resourcesEnded,
				"doctor":    w.doctorEnded,
			}[step]
			if !errors.Is(ended, context.Canceled) {
				t.Fatal(step, by, "was not ended", ended, w.calls())
			}
			if outcome.Status != status || outcome.Code != string(domain.ErrConnectorStart) {
				t.Fatal(step, by, outcome.Status, outcome.Code, w.calls())
			}
			recorded := slices.ContainsFunc(w.calls(), func(event string) bool {
				return event == "client" || event == "start" || strings.HasPrefix(event, "runtime")
			})
			if recorded {
				t.Fatal(step, by, "recorded", w.calls())
			}
		}
	}
}
