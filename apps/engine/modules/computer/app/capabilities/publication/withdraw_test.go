package publication

import (
	"errors"
	"testing"
)

func TestWithdrawAdvancesWithoutAClaim(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Active = true
	if fence, err := h.svc.Withdraw(); err != nil || fence != 1 || h.svc.activation.Active || len(h.stateHeld) != 0 {
		t.Fatal(fence, err)
	}
	h.svc.activation.Exhausted = true
	if fence, err := h.svc.Withdraw(); !errors.Is(err, errUnavailable) || fence != 0 {
		t.Fatal(fence, err)
	}
}
