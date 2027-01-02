package reservation

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// A publication and a start of the connector exclude each other whichever comes
// first, and none is made over a connector that runs.
func TestAPublicationIsRefusedWhileAConnectorStartsOrRuns(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		given func(*world, *Capability)
		code  string
	}{
		"running":  {func(w *world, _ *Capability) { w.running = true }, "CONNECTOR_STOP_REQUIRED"},
		"starting": {func(w *world, _ *Capability) { w.starting = true }, "CONNECTOR_STOP_REQUIRED"},
		"a start that holds the authority": {func(_ *world, s *Capability) {
			s.Take(capabilityport.TakeParams{Holder: capabilityport.HolderStart})
		}, "CONNECTOR_STOP_REQUIRED"},
		// The owner's Connect starts under the hold of its key change.
		"a start under a key change": {func(w *world, s *Capability) {
			s.ReserveKeyChange(ctx)
			w.starting = true
		}, "CONNECTOR_STOP_REQUIRED"},
		"a key change": {func(_ *world, s *Capability) { s.ReserveKeyChange(ctx) }, codeTransition},
		"another change": {func(_ *world, s *Capability) {
			s.Take(capabilityport.TakeParams{Holder: capabilityport.HolderChange})
		}, codeTransition},
	} {
		s, w := open(t)
		row.given(w, s)
		before := s.taken()
		if release, code := s.HoldPublication(ctx); code != row.code || release != nil || s.taken() != before {
			t.Error(name, code, s.taken())
		}
	}

	// A new host publishes before the desktop said what it knows, and beside a
	// check, which holds the slot alone.
	s, w := open(t)
	w.closed, w.checking = true, true
	release, code := s.HoldPublication(ctx)
	if code != "" || release == nil {
		t.Fatal(code)
	}
	if start := s.Take(capabilityport.TakeParams{Holder: capabilityport.HolderStart}).Release; start != nil {
		t.Fatal("a start beside a publication")
	}
	release()
	if start := s.Take(capabilityport.TakeParams{Holder: capabilityport.HolderStart}).Release; start == nil {
		t.Fatal("the publication kept the authority")
	}
}
