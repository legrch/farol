package resume

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// One start of the folder flow for each connector that a change ended, and none
// after a Stop of the owner until he connects.
func TestOnlyWhatAChangeEndedIsGivenBackToTheFolderFlow(t *testing.T) {
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	const none, his = domain.ErrConnectorStart, domain.ErrConnectorDisconnected
	for name, row := range map[string]struct {
		before func(*world)
		want   domain.ConnectorRefusal
	}{
		"nothing ended":               {func(*world) {}, none},
		"a change":                    {func(w *world) { w.changed() }, ""},
		"used up":                     {func(w *world) { w.changed(); w.givesBack() }, none},
		"a second change":             {func(w *world) { w.changed(); w.givesBack(); w.changed() }, ""},
		"his Stop after it, saved":    {func(w *world) { w.changed(); w.told(connector.StopSaved) }, his},
		"his Stop after it, unsaved":  {func(w *world) { w.changed(); w.told(connector.StopUnsaved) }, his},
		"his Stop after it, refused":  {func(w *world) { w.changed(); w.told(connector.StopRefused) }, his},
		"his Stop before it":          {func(w *world) { w.told(connector.StopSaved); w.changed() }, his},
		"a Stop that is not his":      {func(w *world) { w.changed(); w.told(0) }, ""},
		"a Stop under way":            {func(w *world) { w.changed(); w.stopTaken() }, none},
		"he connected":                {func(w *world) { w.changed(); w.started(context.Background()) }, none},
		"he connected, then a change": {func(w *world) { w.told(connector.StopSaved); w.started(context.Background()); w.changed() }, ""},
		"a Connect that he withdrew":  {func(w *world) { w.told(connector.StopSaved); w.started(gone); w.changed() }, his},
		"Quit":                        {func(w *world) { w.changed(); _ = w.service.Close(context.Background()) }, none},
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, ready())
			row.before(w)
			if got := w.givesBack(); got != row.want {
				t.Fatalf("%q, want %q", got, row.want)
			}
		})
	}
}
