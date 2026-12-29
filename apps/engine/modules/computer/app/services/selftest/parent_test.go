package selftest

import "testing"

func TestParentWithoutAnOperationIsSettled(t *testing.T) {
	h := newHarness(t, t.Context())
	if h.parentBegin("", func() {}) || h.parentBegin("parent", nil) || h.v.s.Parent() != "settled" {
		t.Fatal(h.v.s.Parent())
	}
}
