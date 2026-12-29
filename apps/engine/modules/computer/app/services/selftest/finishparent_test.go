package selftest

import (
	"context"
	"testing"
)

func TestParentBlocksAfterAnUncertainEnd(t *testing.T) {
	h := newHarness(t, context.Background())
	cancelled := false
	if !h.parentBegin("parent", func() { cancelled = true }) || h.v.s.Parent() != "pending_operation" || h.v.s.parent.original() != "parent" {
		t.Fatal("parent refused")
	}
	if h.parentBegin("second", func() {}) {
		t.Fatal("second parent admitted")
	}
	_, _ = h.v.FinishParent(context.Background(), FinishParentCommand{Uncertain: true})
	if h.v.s.Parent() != "operation_unknown" || h.parentBegin("next", func() {}) {
		t.Fatal("uncertain parent did not block")
	}
	if !h.v.freezeParent() {
		t.Fatal("blocked parent retired clean")
	}
	_, _ = h.v.StopParent(context.Background(), StopParentCommand{})
	if cancelled {
		t.Fatal("finished parent cancelled again")
	}
}
