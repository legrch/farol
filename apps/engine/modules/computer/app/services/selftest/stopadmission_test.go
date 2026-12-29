package selftest

import (
	"context"
	"testing"
)

func TestStopAdmissionClosesTheStageBeforeItSignalsTheParent(t *testing.T) {
	h := newHarness(t, context.Background())
	stageClosedAtCancel := false
	if !h.parentBegin("parent", func() { stageClosedAtCancel = h.v.s.stageClosed }) {
		t.Fatal("parent refused")
	}
	if _, err := h.v.StopAdmission(context.Background(), StopAdmissionCommand{}); err != nil {
		t.Fatal(err)
	}
	if !h.v.s.stageClosed || !stageClosedAtCancel {
		t.Fatal("parent signalled before stage admission closed", h.v.s.stageClosed, stageClosedAtCancel)
	}
	if h.parentBegin("next", func() {}) {
		t.Fatal("parent admitted after the stop")
	}
}
