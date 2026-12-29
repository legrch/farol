package selftest

import (
	"context"
	"errors"
	"testing"
)

// parentBegin begins the diagnostic parent of operation.
func (h *harness) parentBegin(operation string, cancel context.CancelFunc) bool {
	out, _ := h.v.BeginParent(context.Background(), BeginParentCommand{OperationID: operation, Cancel: cancel})
	return out.Admitted
}

// marker publishes a marker permit while it ends the parent.
func (h *harness) marker(ctx context.Context, publish func()) bool {
	out, _ := h.v.FinishMarker(ctx, FinishMarkerCommand{Publish: publish})
	return out.Published
}

func TestParentRefusedWhileTheLedgerAdmitsNothing(t *testing.T) {
	for name, edit := range map[string]func(*harness){
		"frozen":       func(h *harness) { h.l.state.Frozen = true },
		"draining":     func(h *harness) { h.l.state.Draining = true },
		"reserved":     func(h *harness) { h.l.state.Reserved = true },
		"stage closed": func(h *harness) { _, _ = h.v.CloseStageAdmission(context.Background(), CloseStageAdmissionCommand{}) },
		"retired":      func(h *harness) { h.l.state.Retired = errors.New("retired") },
	} {
		h := newHarness(t, context.Background())
		edit(h)
		if h.parentBegin("parent", func() {}) {
			t.Fatal("parent admitted", name)
		}
	}
}
