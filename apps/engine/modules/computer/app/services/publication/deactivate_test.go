package publication

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestDeactivateClaimsWithdrawsThenReadsTheStore(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Active = true
	out, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"})
	if err != nil || *out != (DeactivateResult{Fence: 1, StoreRevision: 7}) || h.svc.activation.Active || len(h.claimed) != 1 || h.statuses != 1 {
		t.Fatal(out, err)
	}
}

// Refusals keep their order: an ended context claims nothing, a refused
// claim withdraws nothing, an exhausted fence reads no Store, and a Store
// failure after the withdrawal leaves the fence withdrawn.
func TestDeactivateRefusalOrder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var none context.Context
	for name, c := range map[string]context.Context{"nil": none, "ended": ctx} {
		h := newHarness(t)
		if out, err := h.svc.Deactivate(c, DeactivateCommand{OperationID: "op"}); !errors.Is(err, errUnavailable) || out != nil || len(h.claimed) != 0 || len(h.stateHeld) != 0 {
			t.Fatal(name, out, err)
		}
	}
	h := newHarness(t)
	refused := errors.New("claimed")
	h.refuse = refused
	if _, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"}); !errors.Is(err, refused) || h.svc.activation.Revision != 0 || h.statuses != 0 {
		t.Fatal("claim refusal", err)
	}
	h.svc.activation.Revision = math.MaxUint64
	if _, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"}); !errors.Is(err, errUnavailable) || !h.svc.activation.Exhausted || h.statuses != 0 {
		t.Fatal("exhausted", err)
	}
	h = newHarness(t)
	h.statusErr = errStatus
	h.svc.activation.Active = true
	if out, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"}); !errors.Is(err, errStatus) || out != nil || h.svc.activation.Active || h.svc.activation.Revision != 1 {
		t.Fatal("status failure", out, err)
	}
}

// Deactivate never waits for the effects gate.
func TestDeactivateDoesNotTakeTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	h.effects.Lock()
	defer h.effects.Unlock()
	if _, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"}); err != nil {
		t.Fatal(err)
	}
	if out, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil || out.Fence != 2 {
		t.Fatal(out, err)
	}
}
