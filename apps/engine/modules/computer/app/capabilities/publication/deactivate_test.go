package publication

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func TestDeactivateClaimsWithdrawsThenReadsTheStore(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Active = true
	fence, err := h.svc.Deactivate(context.Background(), "op")
	if err != nil || fence != 1 || h.svc.activation.Active || len(h.claimed) != 1 || h.statuses != 1 {
		t.Fatal(fence, err)
	}
}

// Refusals keep their order: an ended context claims nothing, a refused
// claim withdraws nothing, an exhausted fence reads no Store, and a Store
// failure after the withdrawal leaves the fence withdrawn.
func TestDeactivateRefusalOrder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var none context.Context
	for name, c := range map[string]context.Context{
		"nil":   none,
		"ended": ctx,
	} {
		h := newHarness(t)
		if fence, err := h.svc.Deactivate(c, "op"); !refusal.Is(err, workspace.Unavailable()) || fence != 0 || len(h.claimed) != 0 || len(h.stateHeld) != 0 {
			t.Fatal(name, fence, err)
		}
	}
	h := newHarness(t)
	refused := errors.New("claimed")
	h.refuse = refused
	if _, err := h.svc.Deactivate(context.Background(), "op"); !refusal.Is(err, refused) || h.svc.activation.Revision != 0 || h.statuses != 0 {
		t.Fatal("claim refusal", err)
	}
	h.svc.activation.Revision = math.MaxUint64
	if _, err := h.svc.Deactivate(context.Background(), "op"); !refusal.Is(err, workspace.Unavailable()) || !h.svc.activation.Exhausted || h.statuses != 0 {
		t.Fatal("exhausted", err)
	}
	h = newHarness(t)
	h.statusErr = errStatus
	h.svc.activation.Active = true
	if fence, err := h.svc.Deactivate(context.Background(), "op"); !errors.Is(err, errStatus) || fence != 0 || h.svc.activation.Active || h.svc.activation.Revision != 1 {
		t.Fatal("status failure", fence, err)
	}
}

// Deactivate never waits for the effects gate.
func TestDeactivateDoesNotTakeTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	h.effects.Lock()
	defer h.effects.Unlock()
	if _, err := h.svc.Deactivate(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if fence, err := h.svc.Withdraw(); err != nil || fence != 2 {
		t.Fatal(fence, err)
	}
}
