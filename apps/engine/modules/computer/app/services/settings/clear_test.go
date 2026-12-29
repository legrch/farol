package settings

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestRouteClearAndRelease(t *testing.T) {
	s, w := open(t, verified(t))
	ctx := context.Background()
	routed, err := s.Route(ctx, RouteCommand{Route: document.New(), Now: "2026-10-04T09:00:00.000Z"})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, routed.Outcome, Refused, "SETTINGS_INPUT_INVALID")
	w.ready = true
	if routed, err = s.Route(ctx, RouteCommand{Route: document.New(), Now: "2026-10-04T09:00:00.000Z"}); err != nil {
		t.Fatal(err)
	}
	outcome(t, routed.Outcome, Refused, "SETTINGS_INPUT_INVALID")
	cleared, err := s.Clear(ctx, ClearCommand{OperationID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, cleared.Outcome, Refused, "WORKSPACE_MUTATION_NOT_PENDING")
	released, err := s.Release(ctx, ReleaseCommand{OperationID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	outcome(t, released.Outcome, Done, "")
	if w.order() != "" {
		t.Fatal("nothing to do")
	}
}
