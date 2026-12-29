package session

import (
	"context"
	"errors"
	"testing"
)

func TestSelfTestsReadsTheSlotAtEachCall(t *testing.T) {
	h := newHarness(t)
	current := SelfTests(h.service)
	if slot, err := current(context.Background()); slot != nil || !errors.Is(err, errUnavailable) {
		t.Fatal("no slot handed out", slot, err)
	}
	opened := h.open("first")
	if slot, err := current(context.Background()); err != nil || SlotHandle(slot) != SlotHandle(opened) {
		t.Fatal("not the current slot", slot, err)
	}
}
