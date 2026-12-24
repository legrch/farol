package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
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
	if out, _ := h.v.FreezeParent(context.Background(), FreezeParentCommand{}); !out.Busy {
		t.Fatal("blocked parent retired clean")
	}
	_, _ = h.v.StopParent(context.Background(), StopParentCommand{})
	if cancelled {
		t.Fatal("finished parent cancelled again")
	}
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

func TestStopParentCancelsOnlyTheLiveParentAndClosesAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		cancels := 0
		if !h.parentBegin("parent", func() { cancels++ }) {
			t.Fatal("parent refused")
		}
		_, _ = h.v.StopParent(context.Background(), StopParentCommand{})
		if cancels != 1 || h.marker(context.Background(), func() { t.Fatal("marker after stop") }) {
			t.Fatal("stop did not cancel and close", cancels)
		}
		joined := make(chan struct{})
		go func() { _, _ = h.v.WaitParent(context.Background(), WaitParentCommand{}); close(joined) }()
		synctest.Wait()
		select {
		case <-joined:
			t.Fatal("wait returned before the parent finished")
		default:
		}
		_, _ = h.v.FinishParent(context.Background(), FinishParentCommand{})
		synctest.Wait()
		select {
		case <-joined:
		default:
			t.Fatal("wait did not join")
		}
		if h.parentBegin("next", func() {}) || h.v.s.Parent() != "settled" {
			t.Fatal("parent admitted after stop")
		}
	})
}

func TestJoinCollectorsJoinsOnlyTheNamedChildren(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, context.Background())
		named, unnamed := make(chan struct{}), make(chan struct{})
		h.l.records["child"] = &recordDouble{process: &ledger.Process{Collection: named}}
		h.l.records["stranger"] = &recordDouble{process: &ledger.Process{Collection: unnamed}}
		h.collect["parent"] = []string{"child", "missing"}
		if !h.parentBegin("parent", func() {}) {
			t.Fatal("parent refused")
		}
		joined := make(chan struct{})
		go func() { _, _ = h.v.JoinCollectors(context.Background(), JoinCollectorsCommand{}); close(joined) }()
		synctest.Wait()
		select {
		case <-joined:
			t.Fatal("join returned before the child's collector")
		default:
		}
		close(named)
		synctest.Wait()
		select {
		case <-joined:
		default:
			t.Fatal("join waited for a child it does not own")
		}
		h.collect["parent"] = nil
		_, _ = h.v.JoinCollectors(context.Background(), JoinCollectorsCommand{})
		close(unnamed)
	})
}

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
