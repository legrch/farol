package settings

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestRouteClearAndRelease(t *testing.T) {
	s, w := open(t, verified(t))
	ctx := context.Background()
	routed := s.Route(ctx, document.New(), nil, "2026-10-04T09:00:00.000Z")
	outcome(t, routed, Refused, "SETTINGS_INPUT_INVALID")
	w.ready = true
	routed = s.Route(ctx, document.New(), nil, "2026-10-04T09:00:00.000Z")
	outcome(t, routed, Refused, "SETTINGS_INPUT_INVALID")
	cleared := s.Clear(ctx, "x")
	outcome(t, cleared, Refused, "WORKSPACE_MUTATION_NOT_PENDING")
	released := s.Release(ctx, "x")
	outcome(t, released, Done, "")
	if w.order() != "" {
		t.Fatal("nothing to do")
	}
}
