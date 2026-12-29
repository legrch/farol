package resume

import (
	"context"
	"strings"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func (w *world) superseded() {
	w.t.Helper()
	if _, err := w.service.Supersede(context.Background(), SupersedeCommand{}); err != nil {
		w.t.Error(err)
	}
}

// The settings still name the connection as given back after a Stop which they
// did not take. Every start of Farol's own is held, also one decided since, until
// the owner connects or a Stop of his is saved.
func TestAStopThatWasNotSavedHoldsEveryStart(t *testing.T) {
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for name, row := range map[string]struct {
		since  func(*world)
		starts bool
	}{
		"held":                       {func(*world) {}, false},
		"an update's Stop":           {func(w *world) { w.told(0) }, false},
		"a refused Stop":             {func(w *world) { w.told(connector.StopRefused) }, false},
		"a start he withdrew":        {func(w *world) { w.started(gone) }, false},
		"a start of the folder flow": {func(w *world) { w.changed(); w.givesBack() }, false},
		"a command of the owner":     {func(w *world) { w.superseded() }, false},
		"the owner connects":         {func(w *world) { w.started(context.Background()) }, true},
		"the record was made":        {func(w *world) { w.told(connector.StopSaved) }, true},
		"the next was not either":    {func(w *world) { w.told(connector.StopSaved); w.told(connector.StopUnsaved) }, false},
	} {
		for path, gives := range map[string]func(*world){
			"a folder check": func(w *world) { w.state.Running = true; w.write(marked); w.answered() },
			"a called-off update": func(w *world) {
				w.calledOff(drained(w))
			},
		} {
			t.Run(name+"/"+path, func(t *testing.T) {
				w := compose(t, ready())
				w.launch(unsettled)
				w.told(connector.StopUnsaved)
				row.since(w)
				w.events()
				gives(w)
				if events := w.events(); strings.Contains(events, "start") != row.starts || w.State().Running != row.starts {
					t.Fatal(events)
				}
				if w.document().Flag("setup.computer.outcomeUnknown") || w.restoring() {
					t.Fatal("the lost edit is not settled, or the window says that Farol connects")
				}
			})
		}
	}
}
