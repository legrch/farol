package selftest

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestSelectionTakesTheCurrentSlotOncePerCall(t *testing.T) {
	var calls []string
	refusal, held := errors.New("no slot"), guardedSlot()
	selection := Selection(func(context.Context) (*slotFake, error) {
		calls = append(calls, "slot")
		return held, refusal
	}, func(s *slotFake) Connector {
		if s != held {
			t.Fatal("another slot", s)
		}
		calls = append(calls, "over")
		return Connector{Boundary: boundary(), Slot: s}
	})
	if len(calls) != 0 {
		t.Fatal("selected before it was asked", calls)
	}
	if slot, err := selection(context.Background()); slot != nil || err != refusal || !slices.Equal(calls, []string{"slot"}) {
		t.Fatal("refused selection", slot, err, calls)
	}
	refusal, calls = nil, nil
	if slot, err := selection(context.Background()); slot == nil || err != nil || slot.Select == nil || !slices.Equal(calls, []string{"slot", "over"}) {
		t.Fatal("selection", slot, err, calls)
	}
}
