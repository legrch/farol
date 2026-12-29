package authority

import (
	"context"
	"testing"
)

// A publication and a start of the connector exclude each other whichever comes
// first, and none is made over a connector that runs.
func TestAPublicationIsRefusedWhileAConnectorStartsOrRuns(t *testing.T) {
	ctx := context.Background()
	publication := func(s *Service) *ReservePublicationResult {
		result, err := s.ReservePublication(ctx, ReservePublicationCommand{})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for name, row := range map[string]struct {
		given func(*world, *Service)
		code  string
	}{
		"running":  {func(w *world, _ *Service) { w.running = true }, "CONNECTOR_STOP_REQUIRED"},
		"starting": {func(w *world, _ *Service) { w.starting = true }, "CONNECTOR_STOP_REQUIRED"},
		"a start that holds the authority": {func(_ *world, s *Service) {
			_, _ = s.Hold(ctx, HoldCommand{Holder: ConnectorStart})
		}, "CONNECTOR_STOP_REQUIRED"},
		// The owner's Connect starts under the hold of its key change.
		"a start under a key change": {func(w *world, s *Service) {
			_, _ = s.Reserve(ctx, ReserveCommand{})
			w.starting = true
		}, "CONNECTOR_STOP_REQUIRED"},
		"a key change": {func(_ *world, s *Service) { _, _ = s.Reserve(ctx, ReserveCommand{}) }, codeTransition},
		"another change": {func(_ *world, s *Service) {
			_, _ = s.Hold(ctx, HoldCommand{Holder: AuthorityChange})
		}, codeTransition},
	} {
		s, w := open(t)
		row.given(w, s)
		before := s.taken()
		if got := publication(s); got.Status != Refused || got.Code != row.code || got.Release != nil || s.taken() != before {
			t.Error(name, got.Status, got.Code, s.taken())
		}
	}

	// A new host publishes before the desktop said what it knows, and beside a
	// check, which holds the slot alone.
	s, w := open(t)
	w.closed, w.checking = true, true
	got := publication(s)
	if got.Status != Done || got.Release == nil {
		t.Fatal(got.Status, got.Code)
	}
	if start, _ := s.Hold(ctx, HoldCommand{Holder: ConnectorStart}); start.Release != nil {
		t.Fatal("a start beside a publication")
	}
	got.Release()
	if start, _ := s.Hold(ctx, HoldCommand{Holder: ConnectorStart}); start.Release == nil {
		t.Fatal("the publication kept the authority")
	}
}
