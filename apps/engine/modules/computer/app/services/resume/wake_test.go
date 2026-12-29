package resume

import (
	"strings"
	"testing"
)

// A wait that a sleep interrupted begins again in full.
func TestWakeArmsTheWaitAgain(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	w.launch()
	w.events()
	if _, err := w.service.Suspend(deadline(t), SuspendCommand{}); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return w.pending() == 0 })
	if _, err := w.service.Wake(deadline(t), WakeCommand{}); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return w.pending() == 1 })
	w.expect("cancel-wait wait")
	w.set(func() { w.taken["slot"] = false })
	w.fire()
	if events := w.events(); !strings.HasSuffix(events, "start") {
		t.Fatal(events)
	}
}
