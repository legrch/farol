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
	h.svc.active = true
	if _, err := h.svc.Poison(context.Background(), PoisonCommand{}); err != nil || h.svc.active || h.svc.revision != 1 || !h.svc.unknown {
		t.Fatal("poison", err)
	}
	h = newHarness(t)
	h.svc.revision, h.svc.active = math.MaxUint64, true
	if _, err := h.svc.Poison(context.Background(), PoisonCommand{}); err != nil || h.svc.active || !h.svc.exhausted || !h.svc.unknown {
		t.Fatal("exhausted poison", err)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("poison kept a gate")
	}
}
