package settings

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// A superseding change moves the revision also where it changes nothing, so
// that what was decided before it is refused. Elsewhere it adds no step.
func TestASupersedingChangeMovesTheRevision(t *testing.T) {
	s, w := open(t, verified(t))
	w.ready = true
	before := w.file
	over := before.Count("revision")
	clear := func() {
		t.Helper()
		got, err := (Changes{Settings: s}).ForgetRoute(t.Context())
		if err != nil || got.Status != connector.RecordDone || got.Code != "" {
			t.Fatal(got, err)
		}
	}
	clear()
	if w.file.Count("revision") != over+1 || !document.Same(w.file.With("revision", over), before) {
		t.Fatal("without a route: ", string(document.Compact(w.file)))
	}
	routed, err := s.Route(context.Background(), RouteCommand{Route: document.New(), Revision: &over, Now: "2026-10-04T09:00:00.000Z"})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, routed.Outcome, Refused, "SETTINGS_INPUT_INVALID")
	if w.file.At("nativeHosts.taskRoute") != nil {
		t.Fatal("an approval from before the clear was saved")
	}
	s, w = open(t, verified(t).With("nativeHosts.taskRoute", document.New()))
	over = w.file.Count("revision")
	clear()
	if w.file.Count("revision") != over+1 || w.file.At("nativeHosts.taskRoute") != nil {
		t.Fatal("with a route: ", string(document.Compact(w.file)))
	}
}
