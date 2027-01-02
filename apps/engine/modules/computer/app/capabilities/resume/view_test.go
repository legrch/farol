package resume

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Farol says that it is restoring from the run that starts until the connection
// is back or it will not try by itself.
func TestOnlyAStartFarolStillMeansToMakeIsRestoring(t *testing.T) {
	refused := func(code string) capabilityport.ConnectionAnswer {
		return capabilityport.ConnectionAnswer{
			Status: connector.RecordRefused,
			Code:   code,
		}
	}
	t.Run("while the start is under way", func(t *testing.T) {
		w := compose(t, ready())
		under := false
		w.start = func(context.Context) capabilityport.ConnectionAnswer {
			under = w.restoring()
			return refused(string(domain.ErrConnectorStart))
		}
		if w.restoring() {
			t.Fatal("restoring before the launch")
		}
		if got := w.launch(); got != startRefused || !under || w.restoring() {
			t.Fatal(got, under, w.restoring())
		}
	})
	t.Run("not where nothing may resume", func(t *testing.T) {
		w := compose(t, ready())
		crashed := func(command *capabilityport.ConnectionLaunch) { command.PreviousRunClean = false }
		if got := w.launch(crashed); got != skipped || w.restoring() {
			t.Fatal(got, w.restoring())
		}
	})
	t.Run("not after the owner's Stop", func(t *testing.T) {
		w := compose(t, ready())
		w.start = func(context.Context) capabilityport.ConnectionAnswer {
			return refused(string(domain.ErrConnectorRunning))
		}
		if got := w.launch(); got != waiting || !w.restoring() {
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
		if got := w.launch(); got != waiting || !w.restoring() {
			t.Fatal(got, w.restoring())
		}
	})
	t.Run("not for a mark over a run that did not end cleanly", func(t *testing.T) {
		w := compose(t, marked(ready()))
		w.taken["slot"] = true
		crashed := func(command *capabilityport.ConnectionLaunch) { command.PreviousRunClean = false }
		if got := w.launch(crashed); got != waiting || w.restoring() {
			t.Fatal(got, w.restoring())
		}
	})
}
