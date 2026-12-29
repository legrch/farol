package resume

import (
	"strings"
	"testing"
)

// The turn counts the Stops from its beginning, before it asks anything: one
// that is taken and answered during its first question refuses its start.
func TestAStopDuringTheFirstQuestionOfATurnRefusesItsStart(t *testing.T) {
	for name, begin := range map[string]func(*world, func()){
		"after a command": func(w *world, hook func()) {
			hook()
			w.answered()
		},
		"after a wait": func(w *world, hook func()) {
			w.taken["slot"] = true
			w.answered()
			w.taken["slot"] = false
			hook()
			w.fire()
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, ready())
			w.launch(unsettled)
			w.write(marked)
			w.state.Running = true
			begin(w, func() {
				w.reading = func() {
					w.reading = nil
					w.stopTaken()
					w.stopAnswered()
				}
			})
			w.idle()
			events := w.events()
			if !strings.Contains(events, "verify:") || strings.Contains(events, "start") {
				t.Fatal(events)
			}
		})
	}
}
