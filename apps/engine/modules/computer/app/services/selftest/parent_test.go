package selftest

import (
	"context"
	"testing"
)

func TestParentWithoutAnOperationIsSettled(t *testing.T) {
	h := newHarness(t, t.Context())
	if h.parentBegin("", func() {}) || h.parentBegin("parent", nil) || h.v.s.Parent() != "settled" {
		t.Fatal(h.v.s.Parent())
	}
}

func TestFinishMarkerPublishesOnlyWhileItEndsTheLiveParent(t *testing.T) {
	h := newHarness(t, context.Background())
	published := 0
	if h.marker(context.Background(), func() { published++ }) {
		t.Fatal("marker without a parent")
	}
	if !h.parentBegin("parent", func() {}) {
		t.Fatal("parent refused")
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if h.marker(ended, func() { published++ }) || h.marker(context.Background(), nil) {
		t.Fatal("marker after cancellation or without a publication")
	}
	if !h.marker(context.Background(), func() { published++ }) || published != 1 || h.v.s.Parent() != "settled" {
		t.Fatal("marker not published", published)
	}
	if h.parentBegin("", func() {}) || h.parentBegin("next", nil) {
		t.Fatal("parent admitted without an operation or a cancel")
	}
}
