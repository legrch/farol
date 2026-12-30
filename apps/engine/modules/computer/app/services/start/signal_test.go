package start

import (
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"testing"
)

func TestSleepAndTheOwnerExpireAnObservation(t *testing.T) {
	for _, event := range []Signal{suspended, suppressed, closed} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		signal(t, s, event)
		if result := observe(t, s); len(result.Reports) != 0 || samples(w) != 0 {
			t.Fatal(event, result, w.calls())
		}
	}
	// An event during the sample ends what it saw before it acts.
	for _, event := range []Signal{suspended, invalidated} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		w.hooks["sample"] = func() { signal(t, s, event) }
		if result := observe(t, s); len(result.Reports) != 0 || w.called("begin-stop") {
			t.Fatal(event, result, w.calls())
		}
	}
}
