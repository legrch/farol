package publication

import (
	"context"
	"errors"
	"testing"
)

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
