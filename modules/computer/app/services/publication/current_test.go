package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/connector"
)

// Snapshot copies the record, the uncertainty and the attached renewal
// under R; a reader never holds the live record.
func TestSnapshotCopiesUnderTheStateGate(t *testing.T) {
	h := newHarness(t)
	renewal := &Renewal{}
	h.svc.known, h.svc.unknown, h.svc.renewal = &Known{Publication: connector.Publication{Fence: "1"}}, true, renewal
	h.state.Lock()
	done := make(chan *SnapshotResult)
	go func() {
		out, _ := h.svc.Snapshot(context.Background(), SnapshotQuery{})
		done <- out
	}()
	select {
	case <-done:
		t.Fatal("Snapshot did not wait for R")
	default:
	}
	h.state.Unlock()
	out := <-done
	if out.Known == nil || out.Known == h.svc.known || out.Known.Publication.Fence != "1" || !out.Unknown || out.Renewal != renewal {
		t.Fatal(out)
	}
	h.svc.known = nil
	if out, _ := h.svc.Snapshot(context.Background(), SnapshotQuery{}); out.Known != nil {
		t.Fatal("absent record copied", out.Known)
	}
}

// WithCurrent holds F, then R, across one inspection of a copy, and returns
// its refusal unchanged.
func TestWithCurrentInspectsUnderTheFenceAndStateGates(t *testing.T) {
	h := newHarness(t)
	h.svc.revision, h.svc.active, h.svc.exhausted, h.svc.unknown = 3, true, true, true
	h.svc.known = &Known{Publication: connector.Publication{Fence: "3"}, RefreshCount: 2}
	var seen Current
	var fence, state bool
	if _, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{Inspect: func(c Current) error {
		seen, fence, state = c, mutexHeld(&h.fence), mutexHeld(&h.state)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if !fence || !state || seen.Revision != 3 || !seen.Active || !seen.Exhausted || !seen.Unknown || seen.Known == h.svc.known ||
		seen.Known.Publication.Fence != "3" || seen.Known.RefreshCount != 2 {
		t.Fatal(seen, fence, state)
	}
	refused := errors.New("refused")
	if out, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{Inspect: func(Current) error { return refused }}); out != nil || !errors.Is(err, refused) {
		t.Fatal(out, err)
	}
	if out, err := h.svc.WithCurrent(context.Background(), WithCurrentQuery{}); out != nil || !errors.Is(err, errUnavailable) {
		t.Fatal(out, err)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("gate left held")
	}
}

// HoldEffects serializes one effect with the effects gate.
func TestHoldEffectsRunsUnderTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	held := false
	if _, err := h.svc.HoldEffects(context.Background(), HoldEffectsCommand{Run: func() error { held = mutexHeld(&h.effects); return nil }}); err != nil || !held {
		t.Fatal(err, held)
	}
	refused := errors.New("refused")
	if out, err := h.svc.HoldEffects(context.Background(), HoldEffectsCommand{Run: func() error { return refused }}); out != nil || !errors.Is(err, refused) {
		t.Fatal(out, err)
	}
	if out, err := h.svc.HoldEffects(context.Background(), HoldEffectsCommand{}); out != nil || !errors.Is(err, errUnavailable) {
		t.Fatal(out, err)
	}
	if mutexHeld(&h.effects) {
		t.Fatal("effects left held")
	}
}
