package publication

import (
	"context"
	"math"
	"testing"
)

// Poison withdraws the fence before it marks the root unknown, and an
// exhausted fence still ends unknown.
func TestPoisonWithdrawsBeforeUnknown(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Active = true
	if _, err := h.svc.Poison(context.Background(), PoisonCommand{}); err != nil || h.svc.activation.Active || h.svc.activation.Revision != 1 || !h.svc.unknown {
		t.Fatal("poison", err)
	}
	h = newHarness(t)
	h.svc.activation.Revision, h.svc.activation.Active = math.MaxUint64, true
	if _, err := h.svc.Poison(context.Background(), PoisonCommand{}); err != nil || h.svc.activation.Active || !h.svc.activation.Exhausted || !h.svc.unknown {
		t.Fatal("exhausted poison", err)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("poison kept a gate")
	}
}
