package publication

import (
	"context"
	"errors"
	"testing"
)

func TestWithdrawAdvancesWithoutAClaim(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Active = true
	if out, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil || out.Fence != 1 || h.svc.activation.Active || len(h.stateHeld) != 0 {
		t.Fatal(out, err)
	}
	h.svc.activation.Exhausted = true
	if out, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); !errors.Is(err, errUnavailable) || out != nil {
		t.Fatal(out, err)
	}
}
